//go:build unit

package healthservice_test

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	healthservice "idempotency-gateway/internal/transport/http/health-service"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestHandlerHealthEndpoints(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("healthz returns 200 when health check succeeds", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		healthService := NewMockhealthService(ctrl)
		healthService.EXPECT().HealthCheck(gomock.Any()).Return(nil)

		handler := healthservice.NewHandler(healthService, logger)
		req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		resp := rec.Result()
		defer resp.Body.Close()

		require.Equal(t, http.StatusOK, resp.StatusCode)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Empty(t, body)
	})

	t.Run("healthz returns 500 when health check fails", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		expectedErr := errors.New("health check failed")
		healthService := NewMockhealthService(ctrl)
		healthService.EXPECT().HealthCheck(gomock.Any()).Return(expectedErr)

		handler := healthservice.NewHandler(healthService, logger)
		req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		resp := rec.Result()
		defer resp.Body.Close()

		require.Equal(t, http.StatusInternalServerError, resp.StatusCode)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, "Internal Server Error\n", string(body))
	})

	t.Run("readyz returns 200 when readiness check succeeds", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		healthService := NewMockhealthService(ctrl)
		healthService.EXPECT().ReadinessCheck(gomock.Any()).Return(nil)

		handler := healthservice.NewHandler(healthService, logger)
		req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		resp := rec.Result()
		defer resp.Body.Close()

		require.Equal(t, http.StatusOK, resp.StatusCode)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Empty(t, body)
	})

	t.Run("readyz returns 503 when readiness check fails", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		expectedErr := errors.New("database unavailable")
		healthService := NewMockhealthService(ctrl)
		healthService.EXPECT().ReadinessCheck(gomock.Any()).Return(expectedErr)

		handler := healthservice.NewHandler(healthService, logger)
		req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		resp := rec.Result()
		defer resp.Body.Close()

		require.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, "Service Unavailable\n", string(body))
	})
}
