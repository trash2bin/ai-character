GO ?= go
BIN ?= bin/api
PKG ?= ./...
GOLANGCI ?= github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0

.PHONY: help
help:
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "%-12s %s\n", $$1, $$2}'

.PHONY: run
run: ## запустить API локально
	$(GO) run ./cmd/api

.PHONY: build
build: ## собрать бинарь в bin/api
	$(GO) build -trimpath -o $(BIN) ./cmd/api

.PHONY: test
test: ## юнит-тесты
	$(GO) test -race -count=1 $(PKG)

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

.PHONY: check
check: fmt vet test lint ## всё перед коммитом

.PHONY: clean
clean: ## убрать артефакты
	rm -rf bin cover.out
