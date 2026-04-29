package idempotencyservice

import (
	"context"
	"time"

	"idempotency-gateway/internal/domain"
)

type storage interface {
	GetOrCreate(ctx context.Context, record domain.Record) (domain.Record, bool, error)
	Get(ctx context.Context, key domain.RequestKey) (domain.Record, error)
	Update(ctx context.Context, record domain.Record) error
}

type cache interface {
	Get(ctx context.Context, key domain.RequestKey) (domain.Record, bool, error)
	Set(ctx context.Context, key domain.RequestKey, record domain.Record, ttl time.Duration) error
}

type notifier interface {
	Subscribe(ctx context.Context, key domain.RequestKey) (<-chan domain.Record, func(), error)
	Publish(ctx context.Context, key domain.RequestKey, record domain.Record) error
}

type metrics interface {
	RecordMiss(ctx context.Context, namespace string)
	RecordHit(ctx context.Context, namespace string)
	RecordError(ctx context.Context, namespace string, err error)
}
