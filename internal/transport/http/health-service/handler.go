package healthservice

import (
	"log/slog"
	"net/http"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

var tracer = otel.Tracer("idempotency-gateway/transport/http/health-service")

type handler struct {
	healthService healthService
	logger        *slog.Logger
}

func NewHandler(health healthService, logger *slog.Logger) *handler {
	return &handler{
		healthService: health,
		logger:        logger,
	}
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx, span := tracer.Start(r.Context(), "ServeHTTP", trace.WithAttributes(
		attribute.String("http.method", r.Method),
		attribute.String("http.path", r.URL.Path),
	))
	defer span.End()
	r = r.WithContext(ctx)

	switch r.URL.Path {
	case "/healthz":
		h.handleHealthCheck(w, r)
	case "/readyz":
		h.handleReadinessCheck(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (h *handler) handleHealthCheck(w http.ResponseWriter, r *http.Request) {
	if err := h.healthService.HealthCheck(r.Context()); err != nil {
		trace.SpanFromContext(r.Context()).RecordError(err)
		h.logger.ErrorContext(r.Context(), "health check failed", "error", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (h *handler) handleReadinessCheck(w http.ResponseWriter, r *http.Request) {
	if err := h.healthService.ReadinessCheck(r.Context()); err != nil {
		trace.SpanFromContext(r.Context()).RecordError(err)
		h.logger.ErrorContext(r.Context(), "readiness check failed", "error", err)
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
}
