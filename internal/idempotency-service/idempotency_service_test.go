//go:build unit

package idempotencyservice_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"idempotency-gateway/internal/domain"
	idempotencyservice "idempotency-gateway/internal/idempotency-service"

	"github.com/jonboulle/clockwork"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestIdempotencyServiceExecuteBaseFunctionality(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	now := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	clock := clockwork.NewFakeClockAt(now)
	baseTimeout := 2 * time.Second
	cacheTTL := 30 * time.Second
	meta := domain.RequestMeta{
		Key: domain.RequestKey{
			Namespace: "http",
			Name:      "same-key",
		},
		Fingerprint: "fingerprint",
	}
	expectedResponse := domain.Response{RawData: []byte("fresh-response")}
	completedRecord := domain.NewRecord(meta, now)
	completedRecord.SetResponse(expectedResponse)

	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	storage := NewMockstorage(ctrl)
	cache := NewMockcache(ctrl)
	notifier := NewMocknotifier(ctrl)

	t.Run("new request arrived", func(t *testing.T) {
		createdRecord := domain.NewRecord(meta, now)

		gomock.InOrder(
			cache.EXPECT().Get(gomock.Any(), meta.Key).Return(domain.Record{}, false, nil),
			storage.EXPECT().GetOrCreate(gomock.Any(), createdRecord).Return(createdRecord, true, nil),
			storage.EXPECT().Update(gomock.Any(), completedRecord).Return(nil),
			cache.EXPECT().Set(gomock.Any(), meta.Key, completedRecord, cacheTTL).Return(nil),
			notifier.EXPECT().Publish(gomock.Any(), meta.Key, completedRecord).Return(nil),
		)

		service := idempotencyservice.New(storage, cache, notifier, logger, clock, baseTimeout, cacheTTL)
		response, err := service.Execute(ctx, meta, func(context.Context) (domain.Response, error) {
			return expectedResponse, nil
		})

		require.NoError(t, err)
		require.Equal(t, expectedResponse, response)
	})

	t.Run("known request arrived", func(t *testing.T) {
		testCases := []struct {
			name  string
			setup func()
		}{
			{
				name: "cached",
				setup: func() {
					cache.EXPECT().Get(gomock.Any(), meta.Key).Return(completedRecord, true, nil)
					storage.EXPECT().GetOrCreate(gomock.Any(), gomock.Any()).Times(0)
					storage.EXPECT().Update(gomock.Any(), gomock.Any()).Times(0)
					cache.EXPECT().Set(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Times(0)
					notifier.EXPECT().Publish(gomock.Any(), gomock.Any(), gomock.Any()).Times(0)
				},
			},
			{
				name: "non cached",
				setup: func() {
					gomock.InOrder(
						cache.EXPECT().Get(gomock.Any(), meta.Key).Return(domain.Record{}, false, nil),
						storage.EXPECT().GetOrCreate(gomock.Any(), domain.NewRecord(meta, now)).Return(completedRecord, false, nil),
					)
					storage.EXPECT().Update(gomock.Any(), gomock.Any()).Times(0)
					cache.EXPECT().Set(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Times(0)
					notifier.EXPECT().Publish(gomock.Any(), gomock.Any(), gomock.Any()).Times(0)
				},
			},
		}

		for _, tt := range testCases {
			t.Run(tt.name, func(t *testing.T) {
				tt.setup()

				actionCalled := false
				service := idempotencyservice.New(storage, cache, notifier, logger, clock, baseTimeout, cacheTTL)
				response, err := service.Execute(ctx, meta, func(context.Context) (domain.Response, error) {
					actionCalled = true
					return domain.Response{}, nil
				})

				require.NoError(t, err)
				require.Equal(t, expectedResponse, response)
				require.False(t, actionCalled)
			})
		}
	})
}

func TestIdempotencyServiceExecuteWithExistingRecord(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	now := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	clock := clockwork.NewFakeClockAt(now)
	baseTimeout := 2 * time.Second
	cacheTTL := 30 * time.Second
	meta := domain.RequestMeta{
		Key: domain.RequestKey{
			Namespace: "http",
			Name:      "same-key",
		},
		Fingerprint: "fingerprint",
	}

	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	storage := NewMockstorage(ctrl)
	cache := NewMockcache(ctrl)
	notifier := NewMocknotifier(ctrl)

	t.Run("completed record with different fingerprint returns mismatch", func(t *testing.T) {
		storedMeta := meta
		storedMeta.Fingerprint = "another-fingerprint"
		storedRecord := domain.NewRecord(storedMeta, now)
		storedRecord.SetResponse(domain.Response{RawData: []byte("cached-response")})

		cache.EXPECT().Get(gomock.Any(), meta.Key).Return(storedRecord, true, nil)

		actionCalled := false
		service := idempotencyservice.New(storage, cache, notifier, logger, clock, baseTimeout, cacheTTL)
		response, err := service.Execute(ctx, meta, func(context.Context) (domain.Response, error) {
			actionCalled = true
			return domain.Response{}, nil
		})

		require.ErrorIs(t, err, domain.ErrFingerprintMismatch)
		require.Equal(t, domain.Response{}, response)
		require.False(t, actionCalled)
	})

	t.Run("failed record returns stored response and request failed error", func(t *testing.T) {
		failedRecord := domain.NewRecord(meta, now)
		failedRecord.MarkFailed(assert.AnError)
		expectedResponse := failedRecord.Response.TakeOr(domain.Response{})

		cache.EXPECT().Get(gomock.Any(), meta.Key).Return(failedRecord, true, nil)

		actionCalled := false
		service := idempotencyservice.New(storage, cache, notifier, logger, clock, baseTimeout, cacheTTL)
		response, err := service.Execute(ctx, meta, func(context.Context) (domain.Response, error) {
			actionCalled = true
			return domain.Response{}, nil
		})

		require.ErrorIs(t, err, domain.ErrRequestFailed)
		require.Equal(t, expectedResponse, response)
		require.False(t, actionCalled)
	})

	t.Run("in-progress record receives completed result from notifier", func(t *testing.T) {
		inProgressRecord := domain.NewRecord(meta, now)
		completedRecord := domain.NewRecord(meta, now)
		expectedResponse := domain.Response{RawData: []byte("completed-response")}
		completedRecord.SetResponse(expectedResponse)
		updates := make(chan domain.Record, 1)
		updates <- completedRecord
		close(updates)
		unsubscribed := false

		gomock.InOrder(
			cache.EXPECT().Get(gomock.Any(), meta.Key).Return(domain.Record{}, false, nil),
			storage.EXPECT().GetOrCreate(gomock.Any(), domain.NewRecord(meta, now)).Return(inProgressRecord, false, nil),
			notifier.EXPECT().Subscribe(gomock.Any(), meta.Key).Return(updates, func() { unsubscribed = true }, nil),
			cache.EXPECT().Get(gomock.Any(), meta.Key).Return(domain.Record{}, false, nil),
		)

		actionCalled := false
		service := idempotencyservice.New(storage, cache, notifier, logger, clock, baseTimeout, cacheTTL)
		response, err := service.Execute(ctx, meta, func(context.Context) (domain.Response, error) {
			actionCalled = true
			return domain.Response{}, nil
		})

		require.NoError(t, err)
		require.Equal(t, expectedResponse, response)
		require.False(t, actionCalled)
		require.True(t, unsubscribed)
	})

	t.Run("in-progress record falls back to storage when notifier channel closes", func(t *testing.T) {
		inProgressRecord := domain.NewRecord(meta, now)
		completedRecord := domain.NewRecord(meta, now)
		expectedResponse := domain.Response{RawData: []byte("completed-from-storage")}
		completedRecord.SetResponse(expectedResponse)
		updates := make(chan domain.Record)
		close(updates)
		unsubscribed := false

		gomock.InOrder(
			cache.EXPECT().Get(gomock.Any(), meta.Key).Return(domain.Record{}, false, nil),
			storage.EXPECT().GetOrCreate(gomock.Any(), domain.NewRecord(meta, now)).Return(inProgressRecord, false, nil),
			notifier.EXPECT().Subscribe(gomock.Any(), meta.Key).Return(updates, func() { unsubscribed = true }, nil),
			cache.EXPECT().Get(gomock.Any(), meta.Key).Return(domain.Record{}, false, nil),
			storage.EXPECT().Get(gomock.Any(), meta.Key).Return(completedRecord, nil),
		)

		actionCalled := false
		service := idempotencyservice.New(storage, cache, notifier, logger, clock, baseTimeout, cacheTTL)
		response, err := service.Execute(ctx, meta, func(context.Context) (domain.Response, error) {
			actionCalled = true
			return domain.Response{}, nil
		})

		require.NoError(t, err)
		require.Equal(t, expectedResponse, response)
		require.False(t, actionCalled)
		require.True(t, unsubscribed)
	})

	t.Run("in-progress record times out and becomes failed", func(t *testing.T) {
		inProgressRecord := domain.NewRecord(meta, now)
		updates := make(chan domain.Record)
		unsubscribed := false
		timedOutRecord := domain.NewRecord(meta, now)
		timedOutRecord.MarkFailed(assert.AnError)
		expectedResponse := domain.Response{RawData: []byte("request timed out")}

		gomock.InOrder(
			cache.EXPECT().Get(gomock.Any(), meta.Key).Return(domain.Record{}, false, nil),
			storage.EXPECT().GetOrCreate(gomock.Any(), domain.NewRecord(meta, now)).Return(inProgressRecord, false, nil),
			notifier.EXPECT().Subscribe(gomock.Any(), meta.Key).Return(updates, func() { unsubscribed = true }, nil),
			cache.EXPECT().Get(gomock.Any(), meta.Key).Return(domain.Record{}, false, nil),
			storage.EXPECT().Update(gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, gotRecord domain.Record) error {
					require.Equal(t, meta, gotRecord.Meta)
					require.Equal(t, domain.StatusFailed, gotRecord.Status)
					require.Equal(t, expectedResponse, gotRecord.Response.TakeOr(domain.Response{}))
					return nil
				},
			),
			cache.EXPECT().Set(gomock.Any(), meta.Key, gomock.Any(), cacheTTL).DoAndReturn(
				func(_ context.Context, gotKey domain.RequestKey, gotRecord domain.Record, gotTTL time.Duration) error {
					require.Equal(t, meta.Key, gotKey)
					require.Equal(t, domain.StatusFailed, gotRecord.Status)
					require.Equal(t, expectedResponse, gotRecord.Response.TakeOr(domain.Response{}))
					require.Equal(t, cacheTTL, gotTTL)
					return nil
				},
			),
			notifier.EXPECT().Publish(gomock.Any(), meta.Key, gomock.Any()).DoAndReturn(
				func(_ context.Context, gotKey domain.RequestKey, gotRecord domain.Record) error {
					require.Equal(t, meta.Key, gotKey)
					require.Equal(t, domain.StatusFailed, gotRecord.Status)
					require.Equal(t, expectedResponse, gotRecord.Response.TakeOr(domain.Response{}))
					return nil
				},
			),
		)

		actionCalled := false
		service := idempotencyservice.New(storage, cache, notifier, logger, clock, baseTimeout, cacheTTL)
		resultCh := make(chan struct {
			response domain.Response
			err      error
		}, 1)

		go func() {
			response, err := service.Execute(ctx, meta, func(context.Context) (domain.Response, error) {
				actionCalled = true
				return domain.Response{}, nil
			})
			resultCh <- struct {
				response domain.Response
				err      error
			}{response: response, err: err}
		}()

		waitCtx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		require.NoError(t, clock.BlockUntilContext(waitCtx, 1))

		clock.Advance(baseTimeout * 2)

		select {
		case result := <-resultCh:
			require.ErrorIs(t, result.err, domain.ErrRequestFailed)
			require.Equal(t, expectedResponse, result.response)
			require.False(t, actionCalled)
			require.True(t, unsubscribed)
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for Execute to return after advancing fake clock")
		}

		close(updates)
	})
}
