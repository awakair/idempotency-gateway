//go:build unit

package idempotencyservice_test

import (
	"context"
	"errors"
	"testing"

	"idempotency-gateway/internal/domain"
	idempotencyservice "idempotency-gateway/internal/idempotency-service"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

type testContextKey string

func TestMetricsDecoratorExecute(t *testing.T) {
	t.Run("records hit when inner returns cached response without calling action", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		ctx := context.WithValue(context.Background(), testContextKey("key"), "value")
		meta := domain.RequestMeta{
			Key: domain.RequestKey{
				Namespace: "http",
				Name:      "same-key",
			},
			Fingerprint: "fingerprint",
		}
		expectedResponse := domain.Response{RawData: []byte("cached-response")}
		actionCalled := false

		inner := NewMockidempotencyServiceExecutor(ctrl)
		inner.EXPECT().Execute(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
			func(gotCtx context.Context, gotMeta domain.RequestMeta, action func(context.Context) (domain.Response, error)) (domain.Response, error) {
				require.Same(t, ctx, gotCtx)
				require.Equal(t, meta, gotMeta)
				require.NotNil(t, action)
				return expectedResponse, nil
			},
		)

		metrics := NewMockmetrics(ctrl)
		metrics.EXPECT().RecordHit(ctx, "http")
		metrics.EXPECT().RecordMiss(gomock.Any(), gomock.Any()).Times(0)
		metrics.EXPECT().RecordError(gomock.Any(), gomock.Any(), gomock.Any()).Times(0)

		decorator := idempotencyservice.NewMetricsDecorator(inner, metrics)
		response, err := decorator.Execute(ctx, meta, func(context.Context) (domain.Response, error) {
			actionCalled = true
			return domain.Response{}, nil
		})

		require.NoError(t, err)
		require.Equal(t, expectedResponse, response)
		require.False(t, actionCalled)
	})

	t.Run("records miss when inner calls action and returns success", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		ctx := context.WithValue(context.Background(), testContextKey("key"), "value")
		actionCtx := context.WithValue(context.Background(), testContextKey("action-key"), "action-value")
		meta := domain.RequestMeta{
			Key: domain.RequestKey{
				Namespace: "http",
				Name:      "same-key",
			},
			Fingerprint: "fingerprint",
		}
		expectedResponse := domain.Response{RawData: []byte("fresh-response")}
		actionCalled := false

		inner := NewMockidempotencyServiceExecutor(ctrl)
		inner.EXPECT().Execute(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
			func(gotCtx context.Context, gotMeta domain.RequestMeta, action func(context.Context) (domain.Response, error)) (domain.Response, error) {
				require.Same(t, ctx, gotCtx)
				require.Equal(t, meta, gotMeta)
				return action(actionCtx)
			},
		)

		metrics := NewMockmetrics(ctrl)
		metrics.EXPECT().RecordMiss(ctx, "http")
		metrics.EXPECT().RecordHit(gomock.Any(), gomock.Any()).Times(0)
		metrics.EXPECT().RecordError(gomock.Any(), gomock.Any(), gomock.Any()).Times(0)

		decorator := idempotencyservice.NewMetricsDecorator(inner, metrics)
		response, err := decorator.Execute(ctx, meta, func(gotCtx context.Context) (domain.Response, error) {
			actionCalled = true
			require.Same(t, actionCtx, gotCtx)
			return expectedResponse, nil
		})

		require.NoError(t, err)
		require.Equal(t, expectedResponse, response)
		require.True(t, actionCalled)
	})

	t.Run("records only error when inner returns error", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		ctx := context.Background()
		meta := domain.RequestMeta{
			Key: domain.RequestKey{
				Namespace: "payments",
				Name:      "same-key",
			},
			Fingerprint: "fingerprint",
		}
		expectedErr := errors.New("execute failed")

		inner := NewMockidempotencyServiceExecutor(ctrl)
		inner.EXPECT().Execute(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
			func(gotCtx context.Context, gotMeta domain.RequestMeta, action func(context.Context) (domain.Response, error)) (domain.Response, error) {
				require.Equal(t, ctx, gotCtx)
				require.Equal(t, meta, gotMeta)
				require.NotNil(t, action)
				return domain.Response{}, expectedErr
			},
		)

		metrics := NewMockmetrics(ctrl)
		metrics.EXPECT().RecordError(ctx, "payments", expectedErr)
		metrics.EXPECT().RecordHit(gomock.Any(), gomock.Any()).Times(0)
		metrics.EXPECT().RecordMiss(gomock.Any(), gomock.Any()).Times(0)

		decorator := idempotencyservice.NewMetricsDecorator(inner, metrics)
		response, err := decorator.Execute(ctx, meta, func(context.Context) (domain.Response, error) {
			return domain.Response{}, nil
		})

		require.ErrorIs(t, err, expectedErr)
		require.Equal(t, domain.Response{}, response)
	})
}
