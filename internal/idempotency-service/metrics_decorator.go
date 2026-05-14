package idempotencyservice

import (
	"context"

	"idempotency-gateway/internal/domain"
)

type idempotencyServiceExecutor interface {
	Execute(ctx context.Context, meta domain.RequestMeta, action func(context.Context) (domain.Response, error)) (domain.Response, error)
}

type metricsDecorator struct {
	inner   idempotencyServiceExecutor
	metrics metrics
}

func NewMetricsDecorator(inner idempotencyServiceExecutor, m metrics) *metricsDecorator {
	return &metricsDecorator{inner: inner, metrics: m}
}

func (d *metricsDecorator) Execute(ctx context.Context, meta domain.RequestMeta, action func(context.Context) (domain.Response, error)) (domain.Response, error) {
	actionCalled := false
	wrappedAction := func(actionCtx context.Context) (domain.Response, error) {
		actionCalled = true
		return action(actionCtx)
	}

	response, err := d.inner.Execute(ctx, meta, wrappedAction)

	if err != nil {
		d.metrics.RecordError(ctx, meta.Key.Namespace, err)
		return response, err
	}

	if actionCalled {
		d.metrics.RecordMiss(ctx, meta.Key.Namespace)
	} else {
		d.metrics.RecordHit(ctx, meta.Key.Namespace)
	}

	return response, err
}
