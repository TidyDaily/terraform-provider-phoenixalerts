default: fmt lint install generate

build:
	go build -v ./...

install: build
	go install -v ./...

lint:
	golangci-lint run

generate:
	cd tools; go generate ./...

fmt:
	gofmt -s -w -e .

# Unit tests against the in-memory fake API. Safe to run anywhere.
test:
	go test -v -cover -timeout=10m ./...

# Acceptance tests hit the live API. Owner only; see README before running.
testacc:
	TF_ACC=1 go test -v -cover -timeout 30m -run TestAcc ./internal/provider

.PHONY: fmt lint test testacc build install generate
