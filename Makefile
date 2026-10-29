# templ закреплён в go.mod директивой `tool`: `go tool templ` работает без глобальной установки.
# goose v3.26.0 — библиотекой в go.mod (cmd/migrate, миграции встроены), CLI не нужен.
# sqlc v1.30.0 — scripts/sqlc.sh: локальный бинарник той же версии или docker-образ sqlc/sqlc:1.30.0.
SHELL := /bin/bash
GO    ?= go
BIN   := bin/web
CSS_SRC := $(sort $(wildcard web/styles/*.css))
CSS_OUT := web/static/app.css

-include .env
export

.PHONY: setup dev run build test fmt fmt-check vet generate generate-check css db-up db-down check check-rules clean migrate-up migrate-down migrate-status migrate-reset seed db-reset sqlc sqlc-vet

# Одна команда с чистого окружения: .env из примера (если нет), БД, миграции, seed.
setup:
	@test -f .env || { cp .env.example .env; echo "создан .env из .env.example — смените POSTGRES_PASSWORD"; }
	$(MAKE) db-up
	$(MAKE) migrate-up
	$(MAKE) seed
	@echo "готово: make run → http://127.0.0.1:8081"

dev: run

run: generate css
	$(GO) run ./cmd/web

build: generate css
	$(GO) build -trimpath -o $(BIN) ./cmd/web

generate:
	$(GO) tool templ generate

# CI: сгенерированный templ-код в репозитории должен совпадать с результатом генерации.
generate-check: generate
	@git diff --exit-code -- '*_templ.go' || (echo "templ: сгенерированный код устарел, выполните make generate" && exit 1)
	@test -z "$$(git ls-files --others --exclude-standard -- '*_templ.go')" || (echo "templ: незакоммиченные *_templ.go" && exit 1)

# Воспроизводимая сборка CSS без CDN: конкатенация web/styles/*.css в порядке имён.
css: $(CSS_OUT)
$(CSS_OUT): $(CSS_SRC)
	@mkdir -p $(dir $@)
	cat $(CSS_SRC) > $@

test: css
	$(GO) test -race ./...

fmt:
	$(GO) fmt ./...
	$(GO) tool templ fmt web/templates

fmt-check:
	@out="$$(gofmt -l $$(git ls-files '*.go'; git ls-files --others --exclude-standard '*.go'))"; \
	if [ -n "$$out" ]; then echo "gofmt: не отформатированы:"; echo "$$out"; exit 1; fi

vet:
	$(GO) vet ./...

db-up:
	docker compose up -d --wait db

db-down:
	docker compose down

check-rules:
	@bash scripts/check-rules.sh

migrate-up:
	$(GO) run ./cmd/migrate up

migrate-down:
	$(GO) run ./cmd/migrate down

migrate-status:
	$(GO) run ./cmd/migrate status

migrate-reset:
	$(GO) run ./cmd/migrate reset

seed:
	$(GO) run ./cmd/migrate seed

# Чистая схема + seed (только разработка).
db-reset: migrate-reset migrate-up seed

sqlc:
	scripts/sqlc.sh generate

sqlc-vet:
	scripts/sqlc.sh vet

check: fmt-check generate-check vet check-rules test

clean:
	rm -rf bin $(CSS_OUT)
