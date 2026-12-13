.DEFAULT_GOAL := build

# Compose тоже читает .env. Make загружает из него настройки в формате KEY=value.
-include .env
POSTGRES_HOST_PORT ?= 5432
HOST_DATABASE_URL ?= postgres://postgres:postgres@localhost:$(POSTGRES_HOST_PORT)/cashapp?sslmode=disable

PROTOC ?= protoc
PROTOC_GEN_GO ?= protoc-gen-go
PROTOC_GEN_GO_GRPC ?= protoc-gen-go-grpc
PROTO_FILE := ledger/v1/ledger.proto

.PHONY: build test proto migrate-up migrate-down compose-up compose-down logs

build:
	mkdir -p bin
	cd gateway && go build -o ../bin/gateway .
	cd ledger && go build -o ../bin/ledger ./cmd/ledger

test:
	cd gateway && go test ./...
	cd ledger && go test ./...

proto:
	@test "$$($(PROTOC) --version)" = "libprotoc 29.3" || { echo "Install protoc 29.3" >&2; exit 1; }
	@test "$$($(PROTOC_GEN_GO) --version)" = "protoc-gen-go v1.36.5" || { echo "Install protoc-gen-go v1.36.5" >&2; exit 1; }
	@test "$$($(PROTOC_GEN_GO_GRPC) --version)" = "protoc-gen-go-grpc 1.5.1" || { echo "Install protoc-gen-go-grpc v1.5.1" >&2; exit 1; }
	@set -e; for module in gateway ledger; do \
		mkdir -p "$$module/gen"; \
		go_path="example.com/go-services/$$module/gen/ledger/v1"; \
		$(PROTOC) -I proto \
		  --plugin=protoc-gen-go="$$(command -v $(PROTOC_GEN_GO))" \
		  --plugin=protoc-gen-go-grpc="$$(command -v $(PROTOC_GEN_GO_GRPC))" \
		  --go_out="$$module/gen" --go_opt=paths=source_relative --go_opt="M$(PROTO_FILE)=$$go_path" \
		  --go-grpc_out="$$module/gen" --go-grpc_opt=paths=source_relative --go-grpc_opt="M$(PROTO_FILE)=$$go_path" \
		  "$(PROTO_FILE)"; \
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
