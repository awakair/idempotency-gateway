package idempotencyservice

import (
	"context"

	"idempotency-gateway/internal/domain"
)

type idempotencyService interface {
	Execute(ctx context.Context, meta domain.RequestMeta, action func(context.Context) (domain.Response, error)) (domain.Response, error)
}
