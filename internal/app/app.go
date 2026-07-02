package app

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"

	"idempotency-gateway/internal/config"
	healthservice "idempotency-gateway/internal/health-service"
	idempotencyservice "idempotency-gateway/internal/idempotency-service"
	rediscache "idempotency-gateway/internal/infrastructure/cache/redis"
	otelmetrics "idempotency-gateway/internal/infrastructure/metrics/otel"
	redisnotifier "idempotency-gateway/internal/infrastructure/notifier/redis"
	"idempotency-gateway/internal/infrastructure/repository/postgres"
	healthtransport "idempotency-gateway/internal/transport/http/health-service"
	idempotencytransport "idempotency-gateway/internal/transport/http/idempotency-service"
	"idempotency-gateway/pkg/telemetry"

	"github.com/jonboulle/clockwork"
	"github.com/redis/go-redis/v9"
)

type App struct {
	quit  <-chan os.Signal
	clock clockwork.Clock
	cfgs  [][]byte
}

func NewApp(quit <-chan os.Signal, clock clockwork.Clock, cfgs ...[]byte) *App {
	return &App{
		quit:  quit,
		clock: clock,
		cfgs:  cfgs,
	}
}

func (a *App) Run(ctx context.Context) error {
	cfg, err := config.LoadConfig(a.cfgs...)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	tel, err := telemetry.Setup(ctx, cfg.Telemetry)
	if err != nil {
		return fmt.Errorf("setup telemetry: %w", err)
	}

	pgPool, err := postgres.NewPool(ctx, cfg.Postgres)
	if err != nil {
		return fmt.Errorf("setup postgres: %w", err)
	}

	redisClient := setupRedis(cfg.Redis)

	repository := postgres.New(pgPool)
	cache := rediscache.New(redisClient)
	notifier := redisnotifier.New(redisClient)

	metrics, err := otelmetrics.New()
	if err != nil {
		return fmt.Errorf("setup metrics: %w", err)
	}

	baseService := idempotencyservice.New(repository, cache, notifier, tel.Logger, a.clock, cfg.IdempotencyService.BaseTimeout, cfg.IdempotencyService.CacheTTL)
	decorated := idempotencyservice.NewMetricsDecorator(baseService, metrics)

	health := healthservice.New(pgPool)

	upstreamURL, err := url.Parse(cfg.HTTP.UpstreamURL)
	if err != nil {
		return fmt.Errorf("parse upstream url: %w", err)
	}

	idempotencyHandler := idempotencytransport.NewHandler(
		decorated,
		idempotencytransport.NewSingleHostReverseProxy(upstreamURL),
		tel.Logger,
	)

	healthHandler := healthtransport.NewHandler(
		health,
		tel.Logger,
	)

	idempotencyServer := &http.Server{
		Addr:    cfg.HTTP.Addr,
		Handler: idempotencyHandler,
	}

	healthServer := &http.Server{
		Addr:    cfg.HTTP.HealthAddr,
		Handler: healthHandler,
	}

	errCh := make(chan error, 2)
	go func() {
		tel.Logger.InfoContext(ctx, "starting http server", "addr", idempotencyServer.Addr)
		if err := idempotencyServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- fmt.Errorf("http server: %w", err)
		}
	}()

	go func() {
		tel.Logger.InfoContext(ctx, "starting health http server", "addr", healthServer.Addr)
		if err := healthServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- fmt.Errorf("health http server: %w", err)
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-a.quit:
	case <-ctx.Done():
	}

	tel.Logger.InfoContext(ctx, "shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()

	if err := idempotencyServer.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("http server shutdown: %w", err)
	}

	if err := healthServer.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("health http server shutdown: %w", err)
	}

	if err := tel.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("telemetry shutdown: %w", err)
	}

	return nil
}

func setupRedis(cfg config.RedisConfig) *redis.Client {
	return redis.NewClient(&redis.Options{
		Addr:     cfg.Addr,
		Password: cfg.Password,
		DB:       cfg.DB,
	})
}
