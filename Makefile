.PHONY: build test test-race vet fmt-check check dev-gateway dev-worker local-up local-down

build:
	go build ./cmd/...

test:
	go test ./...

test-race:
	go test -race ./...

vet:
	go vet ./...

fmt-check:
	@test -z "$$(gofmt -l .)" || (gofmt -l . && exit 1)

check: fmt-check vet test build

dev-gateway:
	go run ./cmd/api-gateway

dev-worker:
	go run ./cmd/worker

local-up:
	docker compose up -d

local-down:
	docker compose down
