//go:build integration

package postgres_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"idempotency-gateway/internal/config"
	"idempotency-gateway/internal/domain"
	postgresrepo "idempotency-gateway/internal/infrastructure/repository/postgres"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

func TestRepositoryIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	postgresC, cfg := startPostgresContainer(t, ctx)
	defer func() {
		require.NoError(t, postgresC.Terminate(context.Background()))
	}()

	pool, err := postgresrepo.NewPool(ctx, cfg)
	require.NoError(t, err)
	defer pool.Close()

	migrator := postgresrepo.NewMigrator(pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	err = migrator.Migrate(ctx, filepath.Join("migrations"))
	require.NoError(t, err)

	repo := postgresrepo.New(pool)

	t.Run("GetOrCreate creates record", func(t *testing.T) {
		resetRepositoryState(t, ctx, pool)

		now := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
		meta := domain.RequestMeta{
			Key: domain.RequestKey{
				Namespace: "http",
				Name:      "create-key",
			},
			Fingerprint: "create-fingerprint",
		}
		record := domain.NewRecord(meta, now)

		createdRecord, created, err := repo.GetOrCreate(ctx, record)
		require.NoError(t, err)

		require.True(t, created)
		requireEqualRecord(t, record, createdRecord)

		var (
			namespace   string
			name        string
			fingerprint string
			status      string
			response    []byte
			createdAt   time.Time
			version     int
		)
		err = pool.QueryRow(ctx, `
			SELECT namespace, name, fingerprint, status, response, created_at, version
			FROM idempotency_records
			WHERE namespace = $1 AND name = $2
		`, meta.Key.Namespace, meta.Key.Name).Scan(
			&namespace,
			&name,
			&fingerprint,
			&status,
			&response,
			&createdAt,
			&version,
		)
		require.NoError(t, err)
		require.Equal(t, record.Meta.Key.Namespace, namespace)
		require.Equal(t, record.Meta.Key.Name, name)
		require.Equal(t, record.Meta.Fingerprint, fingerprint)
		require.Equal(t, string(record.Status), status)
		require.Nil(t, response)
		require.WithinDuration(t, record.CreatedAt, createdAt, 0)
		require.Equal(t, record.Version, version)
	})

	t.Run("GetOrCreate returns existing record", func(t *testing.T) {
		resetRepositoryState(t, ctx, pool)

		existingMeta := domain.RequestMeta{
			Key: domain.RequestKey{
				Namespace: "http",
				Name:      "existing-key",
			},
			Fingerprint: "existing-fingerprint",
		}
		existing := domain.NewRecord(existingMeta, time.Date(2026, time.February, 3, 4, 5, 6, 0, time.UTC))
		existing.SetResponse(domain.Response{RawData: []byte("stored-response")})
		_, created, err := repo.GetOrCreate(ctx, existing)
		require.NoError(t, err)
		require.True(t, created)

		candidate := domain.NewRecord(domain.RequestMeta{
			Key: domain.RequestKey{
				Namespace: "http",
				Name:      "existing-key",
			},
			Fingerprint: "different-fingerprint",
		}, time.Date(2030, time.January, 1, 0, 0, 0, 0, time.UTC))

		got, created, err := repo.GetOrCreate(ctx, candidate)
		require.NoError(t, err)

		require.False(t, created)
		requireEqualRecord(t, existing, got)

		var fingerprint string
		err = pool.QueryRow(ctx, `
			SELECT fingerprint
			FROM idempotency_records
			WHERE namespace = $1 AND name = $2
		`, existing.Meta.Key.Namespace, existing.Meta.Key.Name).Scan(&fingerprint)
		require.NoError(t, err)
		require.Equal(t, existing.Meta.Fingerprint, fingerprint)
	})

	t.Run("Get returns completed record", func(t *testing.T) {
		resetRepositoryState(t, ctx, pool)

		meta := domain.RequestMeta{
			Key: domain.RequestKey{
				Namespace: "http",
				Name:      "completed-key",
			},
			Fingerprint: "completed-fingerprint",
		}
		stored := domain.NewRecord(meta, time.Date(2026, time.March, 4, 5, 6, 7, 0, time.UTC))
		stored.SetResponse(domain.Response{RawData: []byte("completed-response")})
		_, created, err := repo.GetOrCreate(ctx, stored)
		require.NoError(t, err)
		require.True(t, created)

		got, err := repo.Get(ctx, meta.Key)
		require.NoError(t, err)
		requireEqualRecord(t, stored, got)
	})

	t.Run("Update persists record", func(t *testing.T) {
		resetRepositoryState(t, ctx, pool)

		meta := domain.RequestMeta{
			Key: domain.RequestKey{
				Namespace: "http",
				Name:      "update-key",
			},
			Fingerprint: "update-fingerprint",
		}
		record := domain.NewRecord(meta, time.Date(2026, time.April, 5, 6, 7, 8, 0, time.UTC))
		stored, created, err := repo.GetOrCreate(ctx, record)
		require.NoError(t, err)
		require.True(t, created)
		stored.SetResponse(domain.Response{RawData: []byte("updated-response")})

		err = repo.Update(ctx, stored)
		require.NoError(t, err)

		var (
			status   string
			response []byte
			version  int
		)
		err = pool.QueryRow(ctx, `
			SELECT status, response, version
			FROM idempotency_records
			WHERE namespace = $1 AND name = $2
		`, meta.Key.Namespace, meta.Key.Name).Scan(&status, &response, &version)
		require.NoError(t, err)
		require.Equal(t, string(domain.StatusCompleted), status)
		require.Equal(t, []byte("updated-response"), response)
		require.Equal(t, 1, version)
	})

	t.Run("Update returns version conflict for stale version", func(t *testing.T) {
		resetRepositoryState(t, ctx, pool)

		meta := domain.RequestMeta{
			Key: domain.RequestKey{
				Namespace: "http",
				Name:      "stale-key",
			},
			Fingerprint: "stale-fingerprint",
		}
		record := domain.NewRecord(meta, time.Date(2026, time.May, 6, 7, 8, 9, 0, time.UTC))
		stored, created, err := repo.GetOrCreate(ctx, record)
		require.NoError(t, err)
		require.True(t, created)

		firstUpdate := stored
		firstUpdate.SetResponse(domain.Response{RawData: []byte("fresh-response")})
		err = repo.Update(ctx, firstUpdate)
		require.NoError(t, err)

		secondUpdate := stored
		secondUpdate.SetResponse(domain.Response{RawData: []byte("stale-response")})
		err = repo.Update(ctx, secondUpdate)
		require.ErrorIs(t, err, domain.ErrVersionConflict)

		var response []byte
		err = pool.QueryRow(ctx, `
			SELECT response
			FROM idempotency_records
			WHERE namespace = $1 AND name = $2
		`, meta.Key.Namespace, meta.Key.Name).Scan(&response)
		require.NoError(t, err)
		require.Equal(t, []byte("fresh-response"), response)
	})
}

func startPostgresContainer(t *testing.T, ctx context.Context) (*postgres.PostgresContainer, config.PostgresConfig) {
	t.Helper()

	postgresC, err := postgres.Run(ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("idempotency"),
		postgres.WithUsername("gateway"),
		postgres.WithPassword("gateway"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(60*time.Second),
		),
	)
	require.NoError(t, err)

	host, err := postgresC.Host(ctx)
	require.NoError(t, err)

	port, err := postgresC.MappedPort(ctx, "5432")
	require.NoError(t, err)

	portNumber, err := strconv.Atoi(port.Port())
	require.NoError(t, err)

	waitForTCPPort(t, ctx, host, port.Port())

	return postgresC, config.PostgresConfig{
		Host:     host,
		Port:     portNumber,
		User:     "gateway",
		Password: "gateway",
		DBName:   "idempotency",
		SSLMode:  "disable",
	}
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
			require.FailNow(t, fmt.Sprintf("timed out waiting for postgres tcp endpoint %s: %v", address, err))
		case <-ticker.C:
		}
	}
}

func resetRepositoryState(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()

	_, err := pool.Exec(ctx, "TRUNCATE TABLE idempotency_records")
	require.NoError(t, err)
}

func requireEqualRecord(t *testing.T, expected, actual domain.Record) {
	t.Helper()

	require.Equal(t, expected.Meta, actual.Meta)
	require.Equal(t, expected.Status, actual.Status)
	require.Equal(t, expected.Response, actual.Response)
	require.WithinDuration(t, expected.CreatedAt, actual.CreatedAt, 0)
	require.Equal(t, expected.Version, actual.Version)
}
