package redis

import (
	"context"
	"encoding/json"
	"fmt"

	"idempotency-gateway/internal/domain"

	"github.com/redis/go-redis/v9"
)

type notifier struct {
	client *redis.Client
}

func New(client *redis.Client) *notifier {
	return &notifier{client: client}
}

func (n *notifier) Publish(ctx context.Context, key domain.RequestKey, record domain.Record) error {
	data, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("notifier marshal: %w", err)
	}

	if err := n.client.Publish(ctx, notifierChannel(key), data).Err(); err != nil {
		return fmt.Errorf("notifier publish: %w", err)
	}

	return nil
}

func (n *notifier) Subscribe(ctx context.Context, key domain.RequestKey) (<-chan domain.Record, func(), error) {
	sub := n.client.Subscribe(ctx, notifierChannel(key))

	if _, err := sub.Receive(ctx); err != nil {
		_ = sub.Close()
		return nil, nil, fmt.Errorf("notifier subscribe: %w", err)
	}

	ch := make(chan domain.Record)

	go func() {
		defer close(ch)
		for msg := range sub.Channel() {
			var record domain.Record
			if err := json.Unmarshal([]byte(msg.Payload), &record); err != nil {
				continue
			}
			ch <- record
		}
	}()

	unsubscribe := func() {
		_ = sub.Close()
	}

	return ch, unsubscribe, nil
}

func notifierChannel(key domain.RequestKey) string {
	return "notifier-request-key:" + key.Namespace + ":" + key.Name
}
