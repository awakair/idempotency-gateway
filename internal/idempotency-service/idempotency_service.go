package idempotencyservice

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"idempotency-gateway/internal/domain"
	"idempotency-gateway/pkg/tracing"

	"github.com/jonboulle/clockwork"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

var tracer = otel.Tracer("idempotency-gateway/idempotency-service")

type idempotencyService struct {
	storage     storage
	cache       cache
	notifier    notifier
	logger      *slog.Logger
	clock       clockwork.Clock
	baseTimeout time.Duration
	cacheTTL    time.Duration
}

func New(storage storage, cache cache, notifier notifier, logger *slog.Logger, clock clockwork.Clock, baseTimeout time.Duration, cacheTTL time.Duration) *idempotencyService {
	return &idempotencyService{
		storage:     storage,
		cache:       cache,
		notifier:    notifier,
		logger:      logger,
		clock:       clock,
		baseTimeout: baseTimeout,
		cacheTTL:    cacheTTL,
	}
}

func (s *idempotencyService) Execute(ctx context.Context, meta domain.RequestMeta, action func(context.Context) (domain.Response, error)) (_ domain.Response, err error) {
	ctx, span := tracer.Start(ctx, "Execute", trace.WithAttributes(
		attribute.String("idempotency.namespace", meta.Key.Namespace),
		attribute.String("idempotency.key", meta.Key.Name),
	))
	defer func() { tracing.EndSpan(span, err) }()

	cachedRecord, ok, err := s.cache.Get(ctx, meta.Key)
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to get from cache", "error", err, "namespace", meta.Key.Namespace, "key", meta.Key.Name)
	}
	if ok {
		return s.resolveRecord(ctx, meta, cachedRecord)
	}

	record, created, err := s.storage.GetOrCreate(ctx, domain.NewRecord(meta, s.clock.Now()))
	if err != nil {
		return domain.Response{}, fmt.Errorf("get or create record: %w", err)
	}

	if !created && record.Status == domain.StatusInProgress {
		record, err = s.waitOrExpire(ctx, record)
		if err != nil {
			return domain.Response{}, fmt.Errorf("wait or expire record: %w", err)
		}
	}

	if !created {
		return s.resolveRecord(ctx, meta, record)
	}

	actionCtx, cancel := context.WithTimeout(ctx, s.baseTimeout)
	defer cancel()

	response, actionErr := action(actionCtx)
	if actionErr != nil {
		record.MarkFailed(actionErr)
		if err := s.storage.Update(ctx, record); err != nil {
			s.logger.ErrorContext(ctx, "failed to update record as failed", "error", err, "namespace", meta.Key.Namespace, "key", meta.Key.Name)
		}

		if err := s.cache.Set(ctx, meta.Key, record, s.cacheTTL); err != nil {
			s.logger.ErrorContext(ctx, "failed to set cache for failed record", "error", err, "namespace", meta.Key.Namespace, "key", meta.Key.Name)
		}

		if err := s.notifier.Publish(ctx, meta.Key, record); err != nil {
			s.logger.ErrorContext(ctx, "failed to publish completed record", "error", err, "namespace", meta.Key.Namespace, "key", meta.Key.Name)
		}

		return response, domain.ErrRequestFailed
	}

	record.SetResponse(response)
	if err := s.storage.Update(ctx, record); err != nil {
		return domain.Response{}, fmt.Errorf("update completed record: %w", err)
	}

	if err := s.cache.Set(ctx, meta.Key, record, s.cacheTTL); err != nil {
		s.logger.ErrorContext(ctx, "failed to set cache for completed record", "error", err, "namespace", meta.Key.Namespace, "key", meta.Key.Name)
	}

	if err := s.notifier.Publish(ctx, meta.Key, record); err != nil {
		s.logger.ErrorContext(ctx, "failed to publish completed record", "error", err, "namespace", meta.Key.Namespace, "key", meta.Key.Name)
	}

	return response, nil
}

func (s *idempotencyService) resolveRecord(ctx context.Context, meta domain.RequestMeta, record domain.Record) (domain.Response, error) {
	if record.Meta.Fingerprint != meta.Fingerprint {
		return domain.Response{}, domain.ErrFingerprintMismatch
	}

	switch record.Status {
	case domain.StatusCompleted:
		return record.Response.TakeOr(domain.Response{}), nil
	case domain.StatusFailed:
		return record.Response.TakeOr(domain.Response{}), domain.ErrRequestFailed
	default:
		return domain.Response{}, fmt.Errorf("unexpected record status: %s", record.Status)
	}
}

func (s *idempotencyService) waitOrExpire(ctx context.Context, record domain.Record) (domain.Record, error) {
	ch, unsubscribe, err := s.notifier.Subscribe(ctx, record.Meta.Key)
	if err != nil {
		return domain.Record{}, fmt.Errorf("subscribe for result: %w", err)
	}
	defer unsubscribe()

	timer := s.clock.NewTimer(s.baseTimeout*2 - s.clock.Since(record.CreatedAt))
	defer timer.Stop()

	cached, ok, err := s.cache.Get(ctx, record.Meta.Key)
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to get from cache", "error", err, "namespace", record.Meta.Key.Namespace, "key", record.Meta.Key.Name)
	}
	// subscribed after sending of notification
	if ok && cached.Status != domain.StatusInProgress {
		return cached, nil
	}

	select {
	case <-ctx.Done():
		return domain.Record{}, ctx.Err()
	case updated, ok := <-ch:
		if !ok {
			return s.storage.Get(ctx, record.Meta.Key)
		}
		return updated, nil
	case <-timer.Chan():
		record.MarkFailed(errors.New("request timed out"))
		if err := s.storage.Update(ctx, record); err != nil {
			if errors.Is(err, domain.ErrVersionConflict) {
				return s.storage.Get(ctx, record.Meta.Key)
			}
			return domain.Record{}, fmt.Errorf("update failed record: %w", err)
		}
		if err := s.cache.Set(ctx, record.Meta.Key, record, s.cacheTTL); err != nil {
			s.logger.ErrorContext(ctx, "failed to set cache for timed out record", "error", err, "namespace", record.Meta.Key.Namespace, "key", record.Meta.Key.Name)
		}
		if err := s.notifier.Publish(ctx, record.Meta.Key, record); err != nil {
			s.logger.ErrorContext(ctx, "failed to publish timed out record", "error", err, "namespace", record.Meta.Key.Namespace, "key", record.Meta.Key.Name)
		}
		return record, nil
	}
}
