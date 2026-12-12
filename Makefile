.DEFAULT_GOAL := help
.PHONY: help build up down restart ps logs test test-race cover lint fmt vet tidy

help:
	@echo "build up down restart ps logs test test-race cover lint fmt vet tidy"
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
