.PHONY: generate test-unit test-integration test-all

generate:
	go generate ./...

test-unit: generate
	go test $(shell go list ./... | grep -v '^idempotency-gateway/tests/integration')

test-integration:
	ginkgo -v ./tests/integration/...

test-all: test-unit test-integration
