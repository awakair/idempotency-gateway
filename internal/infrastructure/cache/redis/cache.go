package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"idempotency-gateway/internal/domain"

	"github.com/redis/go-redis/v9"
)

type cache struct {
	client *redis.Client
}

func New(client *redis.Client) *cache {
	return &cache{client: client}
}

func (c *cache) Get(ctx context.Context, key domain.RequestKey) (domain.Record, bool, error) {
	data, err := c.client.Get(ctx, cacheKey(key)).Bytes()
	if errors.Is(err, redis.Nil) {
		return domain.Record{}, false, nil
	}
	if err != nil {
		return domain.Record{}, false, fmt.Errorf("cache get: %w", err)
	}

	var record domain.Record
	if err := json.Unmarshal(data, &record); err != nil {
		return domain.Record{}, false, fmt.Errorf("cache unmarshal: %w", err)
	}

	return record, true, nil
}

func (c *cache) Set(ctx context.Context, key domain.RequestKey, record domain.Record, ttl time.Duration) error {
	data, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("cache marshal: %w", err)
	}

	if err := c.client.Set(ctx, cacheKey(key), data, ttl).Err(); err != nil {
		return fmt.Errorf("cache set: %w", err)
	}

	return nil
}

func cacheKey(key domain.RequestKey) string {
	return "request-key:" + key.Namespace + ":" + key.Name
}
