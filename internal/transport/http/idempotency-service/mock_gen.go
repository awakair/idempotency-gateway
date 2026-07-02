package idempotencyservice

//go:generate mockgen -destination=idempotency_service_mock_gen_test.go -package=idempotencyservice_test . idempotencyService
//go:generate mockgen -destination=proxy_mock_gen_test.go -package=idempotencyservice_test . proxy
