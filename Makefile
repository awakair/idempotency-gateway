.PHONY: generate test-unit test-integration test-acceptance test-all

generate:
	go generate ./...

test-unit: generate
	go test -tags=unit ./...

test-integration: generate
	go test -tags=integration ./...

test-acceptance: generate
	go test -v -tags=acceptance ./...

test-all: test-unit test-integration test-acceptance
