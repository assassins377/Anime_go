# templ закреплён в go.mod директивой `tool`: `go tool templ` работает без глобальной установки.
# goose и sqlc понадобятся в срезе 2; закреплённые версии (ставятся по требованию):
#   go install github.com/pressly/goose/v3/cmd/goose@v3.26.0
#   go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.30.0
SHELL := /bin/bash
GO    ?= go
BIN   := bin/web
CSS_SRC := $(sort $(wildcard web/styles/*.css))
CSS_OUT := web/static/app.css

-include .env
export

.PHONY: dev run build test fmt fmt-check vet generate generate-check css db-up db-down check check-rules clean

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

check: fmt-check vet check-rules test

clean:
	rm -rf bin $(CSS_OUT)
