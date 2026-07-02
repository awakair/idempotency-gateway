//go:build integration

package redis_test

import (
	"context"
	"net"
	"testing"
	"time"

	"idempotency-gateway/internal/domain"
	redisnotifier "idempotency-gateway/internal/infrastructure/notifier/redis"

	redisclient "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	containerredis "github.com/testcontainers/testcontainers-go/modules/redis"
	"github.com/testcontainers/testcontainers-go/wait"
)

func TestNotifierIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	redisC, client := startRedisContainer(t, ctx)
	defer func() {
		require.NoError(t, client.Close())
		require.NoError(t, redisC.Terminate(context.Background()))
	}()

	notifier := redisnotifier.New(client)

	t.Run("Publish delivers record to subscriber", func(t *testing.T) {
		meta := domain.RequestMeta{
			Key: domain.RequestKey{
				Namespace: "http",
				Name:      "publish-key",
			},
			Fingerprint: "publish-fingerprint",
		}
		record := domain.NewRecord(meta, time.Date(2026, time.July, 2, 6, 7, 8, 0, time.UTC))
		record.SetResponse(domain.Response{RawData: []byte("published-response")})

		updates, unsubscribe, err := notifier.Subscribe(ctx, meta.Key)
		require.NoError(t, err)
		defer unsubscribe()

		err = notifier.Publish(ctx, meta.Key, record)
		require.NoError(t, err)

		var got domain.Record
		select {
		case got = <-updates:
			requireEqualRecord(t, record, got)
		case <-time.After(5 * time.Second):
			require.FailNow(t, "timed out waiting for published record")
		}
	})
}

func startRedisContainer(t *testing.T, ctx context.Context) (*containerredis.RedisContainer, *redisclient.Client) {
	t.Helper()

	redisC, err := containerredis.Run(ctx,
		"redis:7-alpine",
		testcontainers.WithWaitStrategy(
			wait.ForLog("Ready to accept connections").
				WithStartupTimeout(60*time.Second),
		),
	)
	require.NoError(t, err)

	host, err := redisC.Host(ctx)
	require.NoError(t, err)

	port, err := redisC.MappedPort(ctx, "6379")
	require.NoError(t, err)

	waitForTCPPort(t, ctx, host, port.Port())

	client := redisclient.NewClient(&redisclient.Options{
		Addr: net.JoinHostPort(host, port.Port()),
	})
	require.NoError(t, client.Ping(ctx).Err())

	return redisC, client
}

func waitForTCPPort(t *testing.T, ctx context.Context, host, port string) {
	t.Helper()

	address := net.JoinHostPort(host, port)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
		if err == nil {
			require.NoError(t, conn.Close())
			return
		}

		select {
		case <-ctx.Done():
			require.FailNow(t, "timed out waiting for redis tcp endpoint", "address: %s, error: %v", address, err)
		case <-ticker.C:
		}
	}
}

func requireEqualRecord(t *testing.T, expected, actual domain.Record) {
	t.Helper()

	require.Equal(t, expected.Meta, actual.Meta)
	require.Equal(t, expected.Status, actual.Status)
	require.Equal(t, expected.Response, actual.Response)
	require.WithinDuration(t, expected.CreatedAt, actual.CreatedAt, 0)
	require.Equal(t, expected.Version, actual.Version)
}
