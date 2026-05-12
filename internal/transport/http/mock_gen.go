package http

//go:generate mockgen -destination=idempotency_service_mock_gen_test.go -package=http_test . idempotencyService
//go:generate mockgen -destination=health_service_mock_gen_test.go -package=http_test . healthService
//go:generate mockgen -destination=proxy_mock_gen_test.go -package=http_test . proxy
