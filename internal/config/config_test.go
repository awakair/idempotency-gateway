//go:build unit

package config_test

import (
	"testing"
	"time"

	"idempotency-gateway/internal/config"
	"idempotency-gateway/pkg/telemetry"

	"github.com/stretchr/testify/require"
)

func TestLoadConfig(t *testing.T) {
	t.Run("loads defaults and applies overrides from multiple configs", func(t *testing.T) {
		cfg, err := config.LoadConfig(
			[]byte(
				"http:\n"+
					"  upstream_url: \"http://upstream-1:8000\"\n"+
					"postgres:\n"+
					"  host: \"postgres-1\"\n"+
					"  user: \"gateway\"\n"+
					"  dbname: \"idempotency\"\n"+
					"redis:\n"+
					"  addr: \"redis-1:6379\"\n"+
					"telemetry:\n"+
					"  logging:\n"+
					"    level: \"debug\"\n",
			),
			[]byte(
				"http:\n"+
					"  addr: \":9090\"\n"+
					"postgres:\n"+
					"  host: \"postgres-2\"\n"+
					"shutdown_timeout: 15s\n",
			),
		)
		require.NoError(t, err)

		require.Equal(t, config.Config{
			HTTP: config.HTTPConfig{
				Addr:        ":9090",
				HealthAddr:  ":8081",
				UpstreamURL: "http://upstream-1:8000",
			},
			IdempotencyService: config.IdempotencyServiceConfig{
				BaseTimeout: 30 * time.Second,
				CacheTTL:    10 * time.Minute,
			},
			Postgres: config.PostgresConfig{
				Host:     "postgres-2",
				Port:     5432,
				User:     "gateway",
				Password: "",
				DBName:   "idempotency",
				SSLMode:  "disable",
			},
			Redis: config.RedisConfig{
				Addr:     "redis-1:6379",
				Password: "",
				DB:       0,
			},
			Telemetry: telemetry.Config{
				ServiceName: "idempotency-gateway",
				Tracing: telemetry.TracingConfig{
					Exporter: telemetry.ExporterConfig{Type: "stdout"},
				},
				Metrics: telemetry.MetricsConfig{
					Exporter: telemetry.ExporterConfig{Type: "stdout"},
				},
				Logging: telemetry.LoggingConfig{
					Level:    "debug",
					Exporter: telemetry.ExporterConfig{Type: "stdout"},
				},
			},
			ShutdownTimeout: 15 * time.Second,
		}, cfg)
	})

	t.Run("returns error for invalid yaml", func(t *testing.T) {
		_, err := config.LoadConfig([]byte("http: ["))
		require.Error(t, err)
		require.ErrorContains(t, err, "unmarshal config")
	})

	t.Run("returns error when resulting config is invalid", func(t *testing.T) {
		_, err := config.LoadConfig([]byte(
			"http:\n" +
				"  upstream_url: \"\"\n" +
				"postgres:\n" +
				"  host: \"\"\n" +
				"  user: \"\"\n" +
				"  dbname: \"\"\n" +
				"redis:\n" +
				"  addr: \"\"\n",
		))
		require.Error(t, err)
		require.ErrorContains(t, err, "validate config")
	})
}
