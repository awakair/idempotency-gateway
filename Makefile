.PHONY: generate test-unit test-acceptance test-all

generate:
	go generate ./...

test-unit: generate
	go test $(shell go list ./... | grep -v '^idempotency-gateway/tests/acceptance')

test-acceptance:
	ginkgo -v ./tests/acceptance/...

test-all: test-unit test-acceptance
