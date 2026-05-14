package idempotencyservice

//go:generate mockgen -destination=idempotency_service_executor_mock_gen_test.go -package=idempotencyservice_test . idempotencyServiceExecutor
//go:generate mockgen -destination=metrics_mock_gen_test.go -package=idempotencyservice_test . metrics
