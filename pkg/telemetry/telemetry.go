package telemetry

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"

	"go.opentelemetry.io/contrib/bridges/otelslog"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploggrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/stdout/stdoutmetric"
	"go.opentelemetry.io/otel/exporters/stdout/stdouttrace"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
)

type Telemetry struct {
	Logger         *slog.Logger
	tracerProvider *sdktrace.TracerProvider
	meterProvider  *metric.MeterProvider
	loggerProvider *sdklog.LoggerProvider
}

func Setup(ctx context.Context, cfg Config) (*Telemetry, error) {
	res, err := resource.New(ctx,
		resource.WithAttributes(semconv.ServiceName(cfg.ServiceName)),
	)
	if err != nil {
		return nil, fmt.Errorf("create otel resource: %w", err)
	}

	tracerProvider, err := setupTracing(ctx, cfg.Tracing, res)
	if err != nil {
		return nil, fmt.Errorf("setup tracing: %w", err)
	}
	otel.SetTracerProvider(tracerProvider)

	meterProvider, err := setupMetrics(ctx, cfg.Metrics, res)
	if err != nil {
		return nil, fmt.Errorf("setup metrics: %w", err)
	}
	otel.SetMeterProvider(meterProvider)

	loggerProvider, logger, err := setupLogging(ctx, cfg.Logging, cfg.ServiceName, res)
	if err != nil {
		return nil, fmt.Errorf("setup logging: %w", err)
	}

	slog.SetDefault(logger)

	return &Telemetry{
		Logger:         logger,
		tracerProvider: tracerProvider,
		meterProvider:  meterProvider,
		loggerProvider: loggerProvider,
	}, nil
}

func (t *Telemetry) Shutdown(ctx context.Context) error {
	var errs []error

	if err := t.tracerProvider.Shutdown(ctx); err != nil {
		errs = append(errs, fmt.Errorf("tracer provider: %w", err))
	}

	if err := t.meterProvider.Shutdown(ctx); err != nil {
		errs = append(errs, fmt.Errorf("meter provider: %w", err))
	}

	if t.loggerProvider != nil {
		if err := t.loggerProvider.Shutdown(ctx); err != nil {
			errs = append(errs, fmt.Errorf("logger provider: %w", err))
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("telemetry shutdown errors: %v", errs)
	}
	return nil
}

func setupTracing(ctx context.Context, cfg TracingConfig, res *resource.Resource) (*sdktrace.TracerProvider, error) {
	var (
		exporter sdktrace.SpanExporter
		err      error
	)

	switch cfg.Exporter.Type {
	case "noop":
		return sdktrace.NewTracerProvider(), nil
	case "stdout":
		exporter, err = stdouttrace.New()
	case "file":
		f, ferr := os.OpenFile(cfg.Exporter.File.Path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if ferr != nil {
			return nil, fmt.Errorf("open trace file: %w", ferr)
		}
		exporter, err = stdouttrace.New(stdouttrace.WithWriter(f))
	case "otlp":
		exporter, err = otlptracegrpc.New(ctx,
			otlptracegrpc.WithEndpoint(cfg.Exporter.OTLP.Endpoint),
			otlptracegrpc.WithInsecure(),
		)
	default:
		return nil, fmt.Errorf("unknown tracing exporter type: %s", cfg.Exporter.Type)
	}
	if err != nil {
		return nil, fmt.Errorf("create trace exporter: %w", err)
	}

	return sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(res),
	), nil
}

func setupMetrics(ctx context.Context, cfg MetricsConfig, res *resource.Resource) (*metric.MeterProvider, error) {
	var reader metric.Reader

	switch cfg.Exporter.Type {
	case "noop":
		return metric.NewMeterProvider(), nil
	case "stdout":
		exporter, err := stdoutmetric.New()
		if err != nil {
			return nil, fmt.Errorf("create stdout metric exporter: %w", err)
		}
		reader = metric.NewPeriodicReader(exporter)
	case "file":
		f, ferr := os.OpenFile(cfg.Exporter.File.Path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if ferr != nil {
			return nil, fmt.Errorf("open metrics file: %w", ferr)
		}
		exporter, err := stdoutmetric.New(stdoutmetric.WithWriter(f))
		if err != nil {
			return nil, fmt.Errorf("create file metric exporter: %w", err)
		}
		reader = metric.NewPeriodicReader(exporter)
	case "otlp":
		exporter, err := otlpmetricgrpc.New(ctx,
			otlpmetricgrpc.WithEndpoint(cfg.Exporter.OTLP.Endpoint),
			otlpmetricgrpc.WithInsecure(),
		)
		if err != nil {
			return nil, fmt.Errorf("create otlp metric exporter: %w", err)
		}
		reader = metric.NewPeriodicReader(exporter)
	default:
		return nil, fmt.Errorf("unknown metrics exporter type: %s", cfg.Exporter.Type)
	}

	return metric.NewMeterProvider(
		metric.WithReader(reader),
		metric.WithResource(res),
	), nil
}

func setupLogging(ctx context.Context, cfg LoggingConfig, serviceName string, res *resource.Resource) (*sdklog.LoggerProvider, *slog.Logger, error) {
	level, err := parseLogLevel(cfg.Level)
	if err != nil {
		return nil, nil, err
	}

	handlerOpts := &slog.HandlerOptions{Level: level}

	switch cfg.Exporter.Type {
	case "noop":
		return nil, slog.New(slog.NewJSONHandler(io.Discard, handlerOpts)), nil
	case "stdout":
		return nil, slog.New(slog.NewJSONHandler(os.Stdout, handlerOpts)), nil
	case "file":
		f, ferr := os.OpenFile(cfg.Exporter.File.Path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if ferr != nil {
			return nil, nil, fmt.Errorf("open log file: %w", ferr)
		}
		return nil, slog.New(slog.NewJSONHandler(f, handlerOpts)), nil
	case "otlp":
		var logExporter sdklog.Exporter
		logExporter, err = otlploggrpc.New(ctx,
			otlploggrpc.WithEndpoint(cfg.Exporter.OTLP.Endpoint),
			otlploggrpc.WithInsecure(),
		)
		if err != nil {
			return nil, nil, fmt.Errorf("create log exporter: %w", err)
		}

		lp := sdklog.NewLoggerProvider(
			sdklog.WithProcessor(sdklog.NewBatchProcessor(logExporter)),
			sdklog.WithResource(res),
		)

		otelHandler := otelslog.NewHandler(serviceName, otelslog.WithLoggerProvider(lp))
		logger := slog.New(&levelFilterHandler{Handler: otelHandler, level: level})
		return lp, logger, nil
	default:
		return nil, nil, fmt.Errorf("unknown logging exporter type: %s", cfg.Exporter.Type)
	}
}

type levelFilterHandler struct {
	slog.Handler
	level slog.Level
}

func (h *levelFilterHandler) Enabled(_ context.Context, l slog.Level) bool {
	return l >= h.level
}

func parseLogLevel(level string) (slog.Level, error) {
	switch level {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("unknown log level: %s", level)
	}
}
