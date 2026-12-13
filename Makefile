GO ?= go
BIN ?= bin/api
PKG ?= ./...
GOLANGCI ?= github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0
SQLC ?= github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1
COMPOSE ?= docker-compose
IMAGE ?= ai-character:local
NPM ?= npm
DB ?= postgres://app:app@localhost:5439/app?sslmode=disable

.PHONY: help
help:
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "%-12s %s\n", $$1, $$2}'

.PHONY: run
run: ## запустить API локально, окружение из .env
	@set -a; [ -f .env ] && . ./.env; set +a; $(GO) run ./cmd/api

.PHONY: build
build: web-build ## собрать клиент и бинарь в bin/api
	$(GO) build -trimpath -o $(BIN) ./cmd/api

.PHONY: build-api
build-api: ## собрать только бинарь, клиент берётся из web/dist
	$(GO) build -trimpath -o $(BIN) ./cmd/api

.PHONY: test
test: ## юнит-тесты
	$(GO) test -race -count=1 $(PKG)

.PHONY: web-install
web-install: ## зависимости клиента
	cd web && $(NPM) ci

.PHONY: web-dev
web-dev: ## dev-сервер клиента с прокси /api на API
	cd web && $(NPM) run dev

.PHONY: web-build
web-build: ## собрать клиент в web/dist для вшивания в бинарь
	cd web && $(NPM) run build

.PHONY: web-test
web-test: ## тесты клиента
	cd web && $(NPM) test

.PHONY: env-check
env-check: ## показать, какие переменные видит API из .env
	@set -a; [ -f .env ] && . ./.env; set +a; \
		printf '%s\n' "ADMIN_MODE=$${ADMIN_MODE:-<не задан>}" "DATABASE_URL=$${DATABASE_URL:-<не задан>}"

.PHONY: test-integration
test-integration: ## тесты вместе с базой из TEST_DATABASE_URL
	TEST_DATABASE_URL='$(DB)' $(GO) test -race -count=1 $(PKG)

.PHONY: generate
generate: ## сгенерировать sqlc из migrations и queries
	@if [ -z "$$(ls internal/db/queries/*.sql 2>/dev/null)" ]; then echo "generate: запросов пока нет"; else $(GO) run $(SQLC) generate; fi

.PHONY: migrate-up
migrate-up: ## накатить миграции
	DATABASE_URL='$(DB)' $(GO) run ./cmd/migrate up

.PHONY: migrate-down-to
migrate-down-to: ## откатить до версии V (make migrate-down-to V=12)
	DATABASE_URL='$(DB)' $(GO) run ./cmd/migrate down-to $(V)

.PHONY: migrate-down
migrate-down: ## откатить миграции
	DATABASE_URL='$(DB)' $(GO) run ./cmd/migrate down

.PHONY: migrate-status
migrate-status: ## состояние миграций
	DATABASE_URL='$(DB)' $(GO) run ./cmd/migrate status

.PHONY: seed-character seed-city seed-life seed-all
seed-character: ## загрузить канон персонажа из docs/seed
	DATABASE_URL='$(DB)' $(GO) run ./cmd/seed -what character

seed-city: ## загрузить город, места и источники новостей из docs/seed
	DATABASE_URL='$(DB)' $(GO) run ./cmd/seed -what city

seed-life: ## загрузить арки и события жизни из docs/seed
	DATABASE_URL='$(DB)' $(GO) run ./cmd/seed -what life

seed-all: ## загрузить весь канон из docs/seed
	DATABASE_URL='$(DB)' $(GO) run ./cmd/seed -what all

.PHONY: cover
cover: ## покрытие в cover.out
	$(GO) test -coverprofile=cover.out $(PKG)
	$(GO) tool cover -func=cover.out | tail -1

.PHONY: fmt
fmt: ## форматирование
	$(GO) fmt $(PKG)

.PHONY: vet
vet: ## go vet
	$(GO) vet $(PKG)

.PHONY: lint
lint: ## golangci-lint
	$(GO) run $(GOLANGCI) run $(PKG)

.PHONY: tidy
tidy: ## go mod tidy
	$(GO) mod tidy

.PHONY: docker-build
docker-build: ## собрать образ
	docker build -t $(IMAGE) .

.PHONY: docker-up
docker-up: ## поднять базу, миграции и API
	$(COMPOSE) up -d --build

.PHONY: docker-down
docker-down: ## остановить контейнеры
	$(COMPOSE) down

.PHONY: docker-migrate
docker-seed: ## загрузить канон внутри образа, без Go на хосте
	$(COMPOSE) run --rm --entrypoint /app/seed api -what all

.PHONY: docker-reindex
docker-reindex: ## переиндексировать лор внутри образа, без Go на хосте
	$(COMPOSE) run --rm --entrypoint /app/reindex api

.PHONY: docker-migrate
docker-migrate: ## накатить миграции в базу из compose
	$(COMPOSE) run --rm migrate up

.PHONY: docker-logs
docker-logs: ## логи API из compose
	$(COMPOSE) logs -f api

.PHONY: check
check: fmt vet test lint ## всё перед коммитом

.PHONY: clean
clean: ## убрать артефакты
	rm -rf bin cover.out

.PHONY: reindex-lore
reindex-lore: ## переиндексировать лор мира для поиска
	@set -a; [ -f .env ] && . ./.env; set +a; $(GO) run ./cmd/reindex

.PHONY: probe-embeddings
probe-embeddings: ## показать модели эмбеддингов провайдера и их размерность
	@set -a; [ -f .env ] && . ./.env; set +a; $(GO) run ./cmd/reindex -probe

.PHONY: memory-search
memory-search: ## проверить поиск: make memory-search USER=<id> Q="что вспомнить"
	@set -a; [ -f .env ] && . ./.env; set +a; $(GO) run ./cmd/reindex -query "$(Q)" -user "$(USER)"
