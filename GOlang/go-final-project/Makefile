.DEFAULT_GOAL := build

# Compose тоже читает .env. Make загружает из него настройки в формате KEY=value.
-include .env
POSTGRES_HOST_PORT ?= 5432
POSTGRES_USER ?= postgres
POSTGRES_DB ?= cashapp
JWT_ISSUER ?= cashapp-auth
JWT_AUDIENCE ?= cashapp
JWT_TTL ?= 15m
export POSTGRES_USER POSTGRES_PASSWORD POSTGRES_DB JWT_SIGNING_SEED JWT_ISSUER JWT_AUDIENCE JWT_TTL
# libpq-переменные не требуют URL-экранирования пароля.
export PGHOST := localhost
export PGPORT := $(POSTGRES_HOST_PORT)
export PGUSER := $(POSTGRES_USER)
export PGPASSWORD := $(POSTGRES_PASSWORD)
export PGDATABASE := $(POSTGRES_DB)
export PGSSLMODE := disable
HOST_DATABASE_URL ?=

.PHONY: build test proto migrate-up migrate-down compose-up compose-down logs

build:
	mkdir -p bin
	cd gateway && go build -o ../bin/gateway .
	cd ledger && go build -o ../bin/ledger ./cmd/ledger

test:
	cd gateway && go test ./...
	cd ledger && go test ./...

proto:
	@set -e; for module in gateway ledger; do \
		mkdir -p "$$module/gen"; \
		protoc -I proto \
		  --go_out="$$module/gen" --go_opt=paths=source_relative \
		  --go-grpc_out="$$module/gen" --go-grpc_opt=paths=source_relative \
		  ledger/v1/ledger.proto; \
	done

migrate-up:
	POSTGRES_HOST_PORT="$(POSTGRES_HOST_PORT)" docker compose up -d --wait --wait-timeout 90 db
	goose -dir ./ledger/migrations postgres "$(HOST_DATABASE_URL)" up

migrate-down:
	goose -dir ./ledger/migrations postgres "$(HOST_DATABASE_URL)" down

compose-up:
	POSTGRES_HOST_PORT="$(POSTGRES_HOST_PORT)" docker compose up -d --build --wait --wait-timeout 90

compose-down:
	POSTGRES_HOST_PORT="$(POSTGRES_HOST_PORT)" docker compose down

logs:
	POSTGRES_HOST_PORT="$(POSTGRES_HOST_PORT)" docker compose logs --tail=100 -f gateway ledger db
