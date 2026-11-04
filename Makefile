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

.PHONY: setup dev run build test fmt fmt-check vet generate generate-check css db-up db-down check check-rules clean migrate-up migrate-down migrate-status migrate-reset seed db-reset sqlc sqlc-vet lint vuln staticcheck backup restore-test mobile-check db-roles db-privileges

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
	$(GO) build -trimpath -o bin/media-worker ./cmd/media-worker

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

# Роли goanime_migrator/goanime_app на существующей БД (новый том создаёт их сам).
db-roles:
	scripts/db/setup-roles.sh

# Фактические привилегии ролей (только чтение).
db-privileges:
	psql "$(ADMIN_DATABASE_URL)" -X -f scripts/db/inspect-privileges.sql

sqlc:
	scripts/sqlc.sh generate

sqlc-vet:
	scripts/sqlc.sh vet

# Статический анализ и уязвимости. Версии закреплены; без установленного инструмента — предупреждение (локально),
# в CI инструменты ставятся явно. Установка: make lint-tools (может долго качать модули).
STATICCHECK_VER := 2025.1.1
GOVULNCHECK_VER := v1.1.4
GOBIN_DIR := $(shell $(GO) env GOPATH)/bin
lint-tools:
	timeout 600 $(GO) install honnef.co/go/tools/cmd/staticcheck@$(STATICCHECK_VER)
	timeout 600 $(GO) install golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VER)

staticcheck:
	@if [ -x "$(GOBIN_DIR)/staticcheck" ]; then $(GOBIN_DIR)/staticcheck ./...; \
	else echo "⚠ staticcheck не установлен (make lint-tools) — пропуск"; [ -z "$$CI" ] || exit 1; fi

vuln:
	@if [ -x "$(GOBIN_DIR)/govulncheck" ]; then timeout 300 $(GOBIN_DIR)/govulncheck ./...; \
	else echo "⚠ govulncheck не установлен (make lint-tools) — пропуск"; [ -z "$$CI" ] || exit 1; fi

lint: staticcheck vuln

# Ротация: BACKUP_KEEP (по умолчанию 7) последних копий в backups/.
backup:
	scripts/backup.sh

restore-test:
	scripts/restore-test.sh

# Мобильная проверка 375px (headless Chromium из кэша Playwright); сервер должен работать на APP_ADDR.
mobile-check:
	node scripts/mobile-check.mjs

check: fmt-check generate-check vet check-rules staticcheck test

clean:
	rm -rf bin $(CSS_OUT)
