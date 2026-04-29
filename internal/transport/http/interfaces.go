package http

import (
	"context"

	"idempotency-gateway/internal/domain"
)

type idempotencyService interface {
	Execute(ctx context.Context, meta domain.RequestMeta, action func(context.Context) (domain.Response, error)) (domain.Response, error)
}

type healthService interface {
	HealthCheck(ctx context.Context) error
	ReadinessCheck(ctx context.Context) error
}
