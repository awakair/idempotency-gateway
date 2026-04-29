package otel

import (
	"context"
	"errors"

	"idempotency-gateway/internal/domain"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

type metrics struct {
	hits   metric.Int64Counter
	misses metric.Int64Counter
	errs   metric.Int64Counter
}

func New() (*metrics, error) {
	meter := otel.Meter("idempotency-gateway")

	hits, err := meter.Int64Counter("idempotency_gateway.hits_total",
		metric.WithDescription("Number of idempotency cache hits"),
	)
	if err != nil {
		return nil, err
	}

	misses, err := meter.Int64Counter("idempotency_gateway.misses_total",
		metric.WithDescription("Number of idempotency cache misses"),
	)
	if err != nil {
		return nil, err
	}

	errs, err := meter.Int64Counter("idempotency_gateway.errors_total",
		metric.WithDescription("Number of idempotency errors"),
	)
	if err != nil {
		return nil, err
	}

	return &metrics{
		hits:   hits,
		misses: misses,
		errs:   errs,
	}, nil
}

func (m *metrics) RecordHit(ctx context.Context, namespace string) {
	m.hits.Add(ctx, 1, metric.WithAttributes(
		attribute.String("namespace", namespace),
	))
}

func (m *metrics) RecordMiss(ctx context.Context, namespace string) {
	m.misses.Add(ctx, 1, metric.WithAttributes(
		attribute.String("namespace", namespace),
	))
}

func (m *metrics) RecordError(ctx context.Context, namespace string, err error) {
	m.errs.Add(ctx, 1, metric.WithAttributes(
		attribute.String("namespace", namespace),
		attribute.String("error_type", errorType(err)),
	))
}

func errorType(err error) string {
	switch {
	case errors.Is(err, domain.ErrFingerprintMismatch):
		return "fingerprint_mismatch"
	case errors.Is(err, domain.ErrRequestFailed):
		return "request_failed"
	default:
		return "unknown"
	}
}
