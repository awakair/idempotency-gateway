package idempotencyservice

//go:generate mockgen -destination=storage_mock_gen_test.go -package=idempotencyservice_test . storage
//go:generate mockgen -destination=cache_mock_gen_test.go -package=idempotencyservice_test . cache
//go:generate mockgen -destination=notifier_mock_gen_test.go -package=idempotencyservice_test . notifier
//go:generate mockgen -destination=idempotency_service_executor_mock_gen_test.go -package=idempotencyservice_test . idempotencyServiceExecutor
//go:generate mockgen -destination=metrics_mock_gen_test.go -package=idempotencyservice_test . metrics
