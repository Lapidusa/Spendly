.DEFAULT_GOAL := help
.PHONY: proto proto-lint proto-check
proto proto-lint proto-check:
	docker compose -f tools/proto/compose.yml run --rm --build generator $@
.PHONY: help build up down restart ps logs test test-race cover lint fmt vet tidy migrate-up migrate-status migrate-auth-up migrate-ledger-up migrate-auth-down migrate-ledger-down test-integration test-integration-race

help:
	@echo "proto proto-lint proto-check build up down restart ps logs test test-race cover lint fmt vet tidy migrate-up migrate-status migrate-auth-up migrate-ledger-up migrate-auth-down migrate-ledger-down test-integration test-integration-race"
build:
	docker compose build
up:
	docker compose up --build -d --wait
down:
	docker compose down
restart:
	docker compose restart
	docker compose up -d --wait
ps:
	docker compose ps
logs:
	docker compose logs --tail=100 -f
test:
	go test ./...
test-race:
ifeq ($(OS),Windows_NT)
	powershell -NoProfile -File scripts/dev.ps1 test-race
else
	go test -race ./...
endif
cover:
	go test -coverprofile=cover.out ./...
	go tool cover -func=cover.out
lint: vet
fmt:
	go fmt ./...
vet:
	go vet ./...
tidy:
	go mod tidy
	go mod verify

migrate-up: migrate-auth-up migrate-ledger-up
migrate-status:
	docker compose run --rm auth-migrate migrate status
	docker compose run --rm ledger-migrate migrate status
migrate-auth-up:
	docker compose run --rm auth-migrate migrate up
migrate-ledger-up:
	docker compose run --rm ledger-migrate migrate up
migrate-auth-down:
	docker compose run --rm auth-migrate migrate down
migrate-ledger-down:
	docker compose run --rm ledger-migrate migrate down
test-integration:
	go run ./tests/integration/cmd/check
test-integration-race:
	go run ./tests/integration/cmd/check -race
