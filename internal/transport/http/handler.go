package http

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sort"

	"idempotency-gateway/internal/domain"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

const headerIdempotencyKey = "Idempotency-Key"

var tracer = otel.Tracer("idempotency-gateway/transport/http")

type proxy interface {
	ServeHTTP(http.ResponseWriter, *http.Request)
}

type handler struct {
	idempotencyService idempotencyService
	healthService      healthService
	proxy              proxy
	logger             *slog.Logger
}

func NewHandler(service idempotencyService, health healthService, proxy proxy, logger *slog.Logger) *handler {
	return &handler{
		idempotencyService: service,
		healthService:      health,
		proxy:              proxy,
		logger:             logger,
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
		return
	case "/readyz":
		h.handleReadinessCheck(w, r)
		return
	}

	key := r.Header.Get(headerIdempotencyKey)
	if key == "" {
		h.proxy.ServeHTTP(w, r)
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		span.RecordError(err)
		h.logger.ErrorContext(ctx, "failed to read request body", "error", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}

	fingerprint := fingerprintRequest(r, body)

	meta := domain.RequestMeta{
		Key: domain.RequestKey{
			Namespace: "http",
			Name:      key,
		},
		Fingerprint: fingerprint,
	}

	response, err := h.idempotencyService.Execute(ctx, meta, func(actionCtx context.Context) (domain.Response, error) {
		r.Body = io.NopCloser(bytes.NewReader(body))
		rec := newResponseRecorder()
		h.proxy.ServeHTTP(rec, r.WithContext(actionCtx))
		return serializeResponse(rec)
	})

	if err != nil {
		statusCode := http.StatusInternalServerError
		errorText := http.StatusText(statusCode)
		switch {
		case errors.Is(err, domain.ErrFingerprintMismatch):
			statusCode = http.StatusUnprocessableEntity
			errorText = "Fingerprint Mismatch"
		case errors.Is(err, domain.ErrRequestFailed):
			statusCode = http.StatusBadGateway
			errorText = http.StatusText(statusCode)
		default:
			h.logger.ErrorContext(ctx, "unknown idempotency service execute error", "error", err)
		}

		span.RecordError(err)
		http.Error(w, errorText, statusCode)
		return
	}

	if err := deserializeResponse(response, w); err != nil {
		span.RecordError(err)
		h.logger.ErrorContext(ctx, "failed to write cached response", "error", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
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

func fingerprintRequest(r *http.Request, body []byte) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s %s\n", r.Method, r.URL.String())

	keys := make([]string, 0, len(r.Header))
	for key := range r.Header {
		if key == headerIdempotencyKey {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		for _, v := range r.Header[key] {
			fmt.Fprintf(h, "%s: %s\n", key, v)
		}
	}
	h.Write(body)
	return fmt.Sprintf("%x", h.Sum(nil))
}
