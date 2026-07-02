//go:build unit

package http_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"idempotency-gateway/internal/domain"
	httptransport "idempotency-gateway/internal/transport/http"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestHandlerWithoutIdempotencyKeyProxiesRequest(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	proxy := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "/payments?foo=bar", r.URL.RequestURI())

		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.Equal(t, "request-body", string(body))

		w.Header().Set("X-Proxy", "called")
		w.WriteHeader(http.StatusCreated)
		_, err = w.Write([]byte("proxied-response"))
		require.NoError(t, err)
	})

	handler := httptransport.NewHandler(nil, nil, proxy, logger)
	req := httptest.NewRequest(http.MethodPost, "/payments?foo=bar", strings.NewReader("request-body"))
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	resp := rec.Result()
	defer resp.Body.Close()

	require.Equal(t, http.StatusCreated, resp.StatusCode)
	require.Equal(t, "called", resp.Header.Get("X-Proxy"))
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, "proxied-response", string(body))
}

func TestHandlerIdempotency(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("does not proxy request in case of matching idempotency key", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		idempotencyService := NewMockidempotencyService(ctrl)
		idempotencyService.EXPECT().Execute(gomock.Any(), gomock.Any(), gomock.Any()).Return(
			domain.Response{RawData: []byte("HTTP/1.1 204 No Content\r\n\r\n")}, nil,
		)

		proxy := NewMockproxy(ctrl)
		proxy.EXPECT().ServeHTTP(gomock.Any(), gomock.Any()).Times(0)

		handler := httptransport.NewHandler(idempotencyService, nil, proxy, logger)
		req := httptest.NewRequest(http.MethodPost, "/payments?foo=bar", strings.NewReader("request-body"))
		req.Header.Set("Idempotency-Key", "same-key")
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)
	})

	t.Run("proxies request and intercepts response", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		var interceptedResponse domain.Response

		idempotencyService := NewMockidempotencyService(ctrl)
		gomock.InOrder(
			idempotencyService.EXPECT().Execute(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, _ domain.RequestMeta, action func(context.Context) (domain.Response, error)) (domain.Response, error) {
					response, err := action(context.Background())
					require.NoError(t, err)
					interceptedResponse = response
					return response, nil
				},
			),
			idempotencyService.EXPECT().Execute(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, _ domain.RequestMeta, _ func(context.Context) (domain.Response, error)) (domain.Response, error) {
					return interceptedResponse, nil
				},
			),
		)

		proxy := NewMockproxy(ctrl)
		proxy.EXPECT().ServeHTTP(gomock.Any(), gomock.Any()).DoAndReturn(
			func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, http.MethodPost, r.Method)
				require.Equal(t, "/payments?foo=bar", r.URL.RequestURI())

				body, err := io.ReadAll(r.Body)
				require.NoError(t, err)
				require.Equal(t, "request-body", string(body))

				w.Header().Add("X-Proxy", "called")
				w.Header().Add("X-Proxy", "again")
				w.WriteHeader(http.StatusCreated)
				_, err = w.Write([]byte("proxied-response"))
				require.NoError(t, err)
			},
		).Times(1)

		handler := httptransport.NewHandler(idempotencyService, nil, proxy, logger)

		firstReq := httptest.NewRequest(http.MethodPost, "/payments?foo=bar", strings.NewReader("request-body"))
		firstReq.Header.Set("Idempotency-Key", "same-key")
		firstRec := httptest.NewRecorder()
		handler.ServeHTTP(firstRec, firstReq)

		secondReq := httptest.NewRequest(http.MethodPost, "/payments?foo=bar", strings.NewReader("request-body"))
		secondReq.Header.Set("Idempotency-Key", "same-key")
		secondRec := httptest.NewRecorder()
		handler.ServeHTTP(secondRec, secondReq)

		firstResp := firstRec.Result()
		defer firstResp.Body.Close()
		secondResp := secondRec.Result()
		defer secondResp.Body.Close()

		require.Equal(t, firstResp.StatusCode, secondResp.StatusCode)
		require.Equal(t, firstResp.Header.Values("X-Proxy"), secondResp.Header.Values("X-Proxy"))

		firstBody, err := io.ReadAll(firstResp.Body)
		require.NoError(t, err)
		secondBody, err := io.ReadAll(secondResp.Body)
		require.NoError(t, err)
		require.Equal(t, firstBody, secondBody)
	})

	t.Run("passes distinct request meta to idempotency service", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		var metas []domain.RequestMeta

		idempotencyService := NewMockidempotencyService(ctrl)
		idempotencyService.EXPECT().Execute(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, meta domain.RequestMeta, _ func(context.Context) (domain.Response, error)) (domain.Response, error) {
				metas = append(metas, meta)
				return domain.Response{RawData: []byte("HTTP/1.1 204 No Content\r\n\r\n")}, nil
			},
		).Times(4)

		proxy := NewMockproxy(ctrl)
		proxy.EXPECT().ServeHTTP(gomock.Any(), gomock.Any()).Times(0)

		handler := httptransport.NewHandler(idempotencyService, nil, proxy, logger)

		requests := []*http.Request{
			httptest.NewRequest(http.MethodPost, "/payments?foo=bar", strings.NewReader("request-body")),
			httptest.NewRequest(http.MethodPut, "/payments?foo=bar", strings.NewReader("request-body")),
			httptest.NewRequest(http.MethodPost, "/payments?foo=baz", strings.NewReader("request-body")),
			httptest.NewRequest(http.MethodPost, "/payments?foo=bar", strings.NewReader("another-request-body")),
		}
		keys := []string{"same-key", "same-key", "another-key", "third-key"}

		for i, req := range requests {
			req.Header.Set("Idempotency-Key", keys[i])

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
		}

		require.Len(t, metas, len(requests))

		require.Equal(t, "http", metas[0].Key.Namespace)
		require.Equal(t, "http", metas[1].Key.Namespace)
		require.Equal(t, "http", metas[2].Key.Namespace)
		require.Equal(t, "http", metas[3].Key.Namespace)

		require.Equal(t, "same-key", metas[0].Key.Name)
		require.Equal(t, "same-key", metas[1].Key.Name)
		require.Equal(t, "another-key", metas[2].Key.Name)
		require.Equal(t, "third-key", metas[3].Key.Name)

		require.NotEmpty(t, metas[0].Fingerprint)
		require.NotEmpty(t, metas[1].Fingerprint)
		require.NotEmpty(t, metas[2].Fingerprint)
		require.NotEmpty(t, metas[3].Fingerprint)
		require.NotEqual(t, metas[0].Fingerprint, metas[1].Fingerprint)
		require.NotEqual(t, metas[0].Fingerprint, metas[2].Fingerprint)
		require.NotEqual(t, metas[0].Fingerprint, metas[3].Fingerprint)
		require.NotEqual(t, metas[1].Fingerprint, metas[2].Fingerprint)
		require.NotEqual(t, metas[1].Fingerprint, metas[3].Fingerprint)
		require.NotEqual(t, metas[2].Fingerprint, metas[3].Fingerprint)

		require.NotEqual(t, metas[0], metas[1])
		require.NotEqual(t, metas[0], metas[2])
		require.NotEqual(t, metas[0], metas[3])
		require.NotEqual(t, metas[1], metas[2])
		require.NotEqual(t, metas[1], metas[3])
		require.NotEqual(t, metas[2], metas[3])
	})

	t.Run("maps idempotency service errors to http statuses", func(t *testing.T) {
		testCases := []struct {
			name       string
			err        error
			statusCode int
			body       string
		}{
			{
				name:       "fingerprint mismatch returns 422",
				err:        domain.ErrFingerprintMismatch,
				statusCode: http.StatusUnprocessableEntity,
				body:       "Fingerprint Mismatch\n",
			},
			{
				name:       "request failed returns 502",
				err:        domain.ErrRequestFailed,
				statusCode: http.StatusBadGateway,
				body:       http.StatusText(http.StatusBadGateway) + "\n",
			},
			{
				name:       "unknown error returns 500",
				err:        errors.New("unexpected execute error"),
				statusCode: http.StatusInternalServerError,
				body:       http.StatusText(http.StatusInternalServerError) + "\n",
			},
		}

		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				ctrl := gomock.NewController(t)
				defer ctrl.Finish()

				idempotencyService := NewMockidempotencyService(ctrl)
				idempotencyService.EXPECT().Execute(gomock.Any(), gomock.Any(), gomock.Any()).Return(
					domain.Response{}, tc.err,
				)

				proxy := NewMockproxy(ctrl)
				proxy.EXPECT().ServeHTTP(gomock.Any(), gomock.Any()).Times(0)

				handler := httptransport.NewHandler(idempotencyService, nil, proxy, logger)
				req := httptest.NewRequest(http.MethodPost, "/payments?foo=bar", strings.NewReader("request-body"))
				req.Header.Set("Idempotency-Key", "same-key")
				rec := httptest.NewRecorder()

				handler.ServeHTTP(rec, req)

				resp := rec.Result()
				defer resp.Body.Close()

				require.Equal(t, tc.statusCode, resp.StatusCode)
				body, err := io.ReadAll(resp.Body)
				require.NoError(t, err)
				require.Equal(t, tc.body, string(body))
			})
		}
	})

	t.Run("returns 500 when cached response is corrupted", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		idempotencyService := NewMockidempotencyService(ctrl)
		idempotencyService.EXPECT().Execute(gomock.Any(), gomock.Any(), gomock.Any()).Return(
			domain.Response{RawData: []byte("corrupted response")}, nil,
		)

		proxy := NewMockproxy(ctrl)
		proxy.EXPECT().ServeHTTP(gomock.Any(), gomock.Any()).Times(0)

		handler := httptransport.NewHandler(idempotencyService, nil, proxy, logger)
		req := httptest.NewRequest(http.MethodPost, "/payments?foo=bar", strings.NewReader("request-body"))
		req.Header.Set("Idempotency-Key", "same-key")
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		resp := rec.Result()
		defer resp.Body.Close()

		require.Equal(t, http.StatusInternalServerError, resp.StatusCode)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, "Internal Server Error\n", string(body))
	})

	t.Run("returns 500 when request body cannot be read", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		idempotencyService := NewMockidempotencyService(ctrl)
		idempotencyService.EXPECT().Execute(gomock.Any(), gomock.Any(), gomock.Any()).Times(0)

		proxy := NewMockproxy(ctrl)
		proxy.EXPECT().ServeHTTP(gomock.Any(), gomock.Any()).Times(0)

		handler := httptransport.NewHandler(idempotencyService, nil, proxy, logger)
		req := httptest.NewRequest(http.MethodPost, "/payments?foo=bar", nil)
		req.Header.Set("Idempotency-Key", "same-key")
		req.Body = io.NopCloser(iotest.ErrReader(errors.New("read body failed")))
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		resp := rec.Result()
		defer resp.Body.Close()

		require.Equal(t, http.StatusInternalServerError, resp.StatusCode)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, "Internal Server Error\n", string(body))
	})
}

func TestHandlerHealthEndpoints(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("healthz returns 200 when health check succeeds", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		idempotencyService := NewMockidempotencyService(ctrl)
		healthService := NewMockhealthService(ctrl)
		healthService.EXPECT().HealthCheck(gomock.Any()).Return(nil)

		handler := httptransport.NewHandler(idempotencyService, healthService, nil, logger)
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
		idempotencyService := NewMockidempotencyService(ctrl)
		healthService := NewMockhealthService(ctrl)
		healthService.EXPECT().HealthCheck(gomock.Any()).Return(expectedErr)

		handler := httptransport.NewHandler(idempotencyService, healthService, nil, logger)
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

		idempotencyService := NewMockidempotencyService(ctrl)
		healthService := NewMockhealthService(ctrl)
		healthService.EXPECT().ReadinessCheck(gomock.Any()).Return(nil)

		handler := httptransport.NewHandler(idempotencyService, healthService, nil, logger)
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
		idempotencyService := NewMockidempotencyService(ctrl)
		healthService := NewMockhealthService(ctrl)
		healthService.EXPECT().ReadinessCheck(gomock.Any()).Return(expectedErr)

		handler := httptransport.NewHandler(idempotencyService, healthService, nil, logger)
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
