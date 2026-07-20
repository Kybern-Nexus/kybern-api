.PHONY: build test test-race test-migrations test-outbox test-worker test-redis vet fmt-check check dev-gateway dev-worker migrate-up migrate-down migrate-version local-up local-down

MIGRATION_TEST_DATABASE_URL ?= postgres://kybern:kybern_local@localhost:5435/kybern_v2?sslmode=disable
OUTBOX_TEST_DATABASE_URL ?= $(MIGRATION_TEST_DATABASE_URL)
WORKER_TEST_DATABASE_URL ?= $(MIGRATION_TEST_DATABASE_URL)
REDIS_TEST_URL ?= redis://localhost:6379/0

build:
	go build ./cmd/...

test:
	go test ./...

test-race:
	go test -race ./...

test-migrations:
	TEST_DATABASE_URL='$(MIGRATION_TEST_DATABASE_URL)' go test -count=1 -run '^TestMigrationsAgainstPostgreSQL$$' ./internal/platform/migration

test-outbox:
	TEST_DATABASE_URL='$(OUTBOX_TEST_DATABASE_URL)' go test -count=1 -run 'AgainstPostgreSQL$$' ./internal/platform/outbox

test-worker:
	TEST_DATABASE_URL='$(WORKER_TEST_DATABASE_URL)' go test -count=1 -run 'AgainstPostgreSQL$$' ./internal/platform/worker

test-redis:
	TEST_REDIS_URL='$(REDIS_TEST_URL)' go test -count=1 -run 'AgainstRedis$$' ./internal/platform/redis ./internal/gateway/ratelimit ./internal/gateway/httpapi

vet:
	go vet ./...

fmt-check:
	@test -z "$$(gofmt -l .)" || (gofmt -l . && exit 1)

check: fmt-check vet test build

dev-gateway:
	go run ./cmd/api-gateway

dev-worker:
	go run ./cmd/worker

migrate-up:
	go run ./cmd/migrate up

migrate-down:
	go run ./cmd/migrate down 1

migrate-version:
	go run ./cmd/migrate version

local-up:
	docker compose up -d

local-down:
	docker compose down
