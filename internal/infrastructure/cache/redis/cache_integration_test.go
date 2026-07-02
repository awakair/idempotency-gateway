//go:build integration

package redis_test

import (
	"context"
	"net"
	"testing"
	"time"

	"idempotency-gateway/internal/domain"
	rediscache "idempotency-gateway/internal/infrastructure/cache/redis"

	redisclient "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	containerredis "github.com/testcontainers/testcontainers-go/modules/redis"
	"github.com/testcontainers/testcontainers-go/wait"
)

func TestCacheIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	redisC, client := startRedisContainer(t, ctx)
	defer func() {
		require.NoError(t, client.Close())
		require.NoError(t, redisC.Terminate(context.Background()))
	}()

	cache := rediscache.New(client)

	t.Run("Get returns miss for absent record", func(t *testing.T) {
		resetCacheState(t, ctx, client)

		got, ok, err := cache.Get(ctx, domain.RequestKey{Namespace: "http", Name: "absent-key"})
		require.NoError(t, err)
		require.False(t, ok)
		require.Equal(t, domain.Record{}, got)
	})

	t.Run("Set stores record", func(t *testing.T) {
		resetCacheState(t, ctx, client)

		meta := domain.RequestMeta{
			Key: domain.RequestKey{
				Namespace: "http",
				Name:      "stored-key",
			},
			Fingerprint: "stored-fingerprint",
		}
		record := domain.NewRecord(meta, time.Date(2026, time.July, 2, 3, 4, 5, 0, time.UTC))
		record.SetResponse(domain.Response{RawData: []byte("stored-response")})

		err := cache.Set(ctx, meta.Key, record, 0)
		require.NoError(t, err)

		got, ok, err := cache.Get(ctx, meta.Key)
		require.NoError(t, err)
		require.True(t, ok)
		requireEqualRecord(t, record, got)
	})

	t.Run("Get returns miss after ttl expiration", func(t *testing.T) {
		resetCacheState(t, ctx, client)

		meta := domain.RequestMeta{
			Key: domain.RequestKey{
				Namespace: "http",
				Name:      "expiring-key",
			},
			Fingerprint: "expiring-fingerprint",
		}
		record := domain.NewRecord(meta, time.Date(2026, time.July, 2, 4, 5, 6, 0, time.UTC))

		err := cache.Set(ctx, meta.Key, record, 50*time.Millisecond)
		require.NoError(t, err)

		require.Eventually(t, func() bool {
			_, ok, err := cache.Get(ctx, meta.Key)
			require.NoError(t, err)
			return !ok
		}, time.Second, 20*time.Millisecond)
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

func resetCacheState(t *testing.T, ctx context.Context, client *redisclient.Client) {
	t.Helper()

	require.NoError(t, client.FlushDB(ctx).Err())
}

func requireEqualRecord(t *testing.T, expected, actual domain.Record) {
	t.Helper()

	require.Equal(t, expected.Meta, actual.Meta)
	require.Equal(t, expected.Status, actual.Status)
	require.Equal(t, expected.Response, actual.Response)
	require.WithinDuration(t, expected.CreatedAt, actual.CreatedAt, 0)
	require.Equal(t, expected.Version, actual.Version)
}
