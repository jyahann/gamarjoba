GOOSE_VERSION ?= v3.24.1
DATABASE_URL ?=
COMPOSE ?= $(shell docker compose version >/dev/null 2>&1 && echo "docker compose" || echo "docker-compose")

.PHONY: fmt lint test test-integration build run-api run-bot run-worker infra-up infra-down migrate-up migrate-down

fmt:
	go fmt ./...

lint:
	go vet ./...

test:
	go test ./...

test-integration: migrate-up
	go test -p=1 -count=1 -tags=integration ./internal/adapters/postgres/... ./internal/adapters/minio/... ./internal/resumeupload/...

build:
	mkdir -p bin
	go build -o bin/api ./cmd/api
	go build -o bin/bot ./cmd/bot
	go build -o bin/worker ./cmd/worker

run-api:
	go run ./cmd/api

run-bot:
	go run ./cmd/bot

run-worker:
	go run ./cmd/worker

infra-up:
	$(COMPOSE) up -d

infra-down:
	$(COMPOSE) down

migrate-up:
	@test -n "$(DATABASE_URL)" || (echo "DATABASE_URL is required" && exit 1)
	go run github.com/pressly/goose/v3/cmd/goose@$(GOOSE_VERSION) -dir migrations postgres "$(DATABASE_URL)" up

migrate-down:
	@test -n "$(DATABASE_URL)" || (echo "DATABASE_URL is required" && exit 1)
	go run github.com/pressly/goose/v3/cmd/goose@$(GOOSE_VERSION) -dir migrations postgres "$(DATABASE_URL)" down
