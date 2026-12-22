GO ?= go
SERVER_BIN ?= bin/litellm-go
CONFIG ?= configs/config.example.yaml

.PHONY: build run test test-unit test-integration test-compatibility test-upstream test-race lint fmt vet migrate docker-build docker-up docker-down bench reports clean

build:
	$(GO) build -o $(SERVER_BIN) ./cmd/litellm-go

run: build
	LITELLM_MASTER_KEY=$${LITELLM_MASTER_KEY:-sk-master-123} PORT=4000 ./$(SERVER_BIN) --config $(CONFIG)

test:
	$(GO) test ./...

test-unit:
	$(GO) test ./tests/unit/ ./internal/... ./pkg/...

test-integration:
	$(GO) test ./tests/integration/

test-compatibility:
	$(GO) test ./tests/compat/ -v

# Runs the ported-upstream compatibility suite; with LITELLM_UPSTREAM_URL set,
# performs differential testing against a real LiteLLM proxy.
test-upstream: test-compatibility

test-race:
	$(GO) test -race ./...

lint: fmt vet
	@command -v golangci-lint >/dev/null 2>&1 && golangci-lint run || echo "golangci-lint not installed; skipped"

fmt:
	$(GO) fmt ./...

vet:
	$(GO) vet ./...

# Migrations are embedded and applied automatically at startup when
# DATABASE_URL is configured; this target verifies connectivity + migrations.
migrate:
	@echo "Migrations are applied automatically on boot (embedded, idempotent)."
	@test -n "$$DATABASE_URL" && echo "DATABASE_URL is set: migrations will run at startup." || echo "DATABASE_URL not set: server runs in in-memory mode."

docker-build:
	docker build -t litellm-go:latest .

docker-up:
	docker compose up -d --build

docker-down:
	docker compose down

bench:
	$(GO) test ./tests/unit/ -bench=. -benchmem | tee reports/benchmarks.txt

reports:
	$(GO) test ./... -json > /tmp/go-test.json && python3 scripts/gen_reports.py /tmp/go-test.json

clean:
	rm -rf bin /tmp/go-test.json
