GOLANGCI_LINT_VERSION := v2.12.2
GOLANGCI_LINT ?= $(CURDIR)/.bin/golangci-lint
GOLANGCI_LINT_CACHE := $(CURDIR)/.cache/golangci-lint
export GOLANGCI_LINT_CACHE

VERSION ?= dev
COMMIT ?= $(shell git rev-parse HEAD 2>/dev/null || echo unknown)
BUILD_DATE ?= unknown
BUILD_LDFLAGS := -X campfire/internal/shared/buildinfo.Version=$(VERSION) -X campfire/internal/shared/buildinfo.Commit=$(COMMIT) -X campfire/internal/shared/buildinfo.Date=$(BUILD_DATE)

.PHONY: dependencies dependencies-backend dependencies-frontend \
	build build-ui typecheck-ui build-campfire build-spark \
	test test-backend test-go test-harness test-frontend test-postgres \
	format format-backend format-frontend format-check format-check-backend format-check-frontend \
	lint lint-backend lint-frontend vet check tools hooks pre-push dev dev-mock dev-ui preview

dependencies: dependencies-backend dependencies-frontend

dependencies-backend:
	go -C backend mod download

dependencies-frontend:
	pnpm --dir web install --frozen-lockfile
	pnpm --dir e2e install --frozen-lockfile

build: build-campfire build-spark

build-campfire: build-ui build-spark-bundles
	node scripts/prepare-ui.mjs
	go -C backend build -tags production -buildvcs=false -trimpath -ldflags '$(BUILD_LDFLAGS)' -o ../bin/campfire ./cmd/campfire
	go -C backend test -tags production -ldflags '$(BUILD_LDFLAGS)' ./internal/campfire/webui ./internal/campfire/sparkbundle

build-spark:
	go -C backend build -buildvcs=false -trimpath -ldflags '$(BUILD_LDFLAGS)' -o ../bin/spark ./cmd/spark

.PHONY: build-spark-bundles
build-spark-bundles:
	VERSION='$(VERSION)' COMMIT='$(COMMIT)' BUILD_DATE='$(BUILD_DATE)' bash scripts/build-spark-bundles.sh

typecheck-ui:
	pnpm --dir web run typecheck

build-ui: typecheck-ui
	pnpm --dir web run bundle

test: test-backend test-frontend

test-backend: test-go test-harness

# API tests exercise real password hashing under the race detector.
test-go:
	go -C backend test -race -timeout 20m ./...

test-harness:
	go -C backend test -race -tags=e2e ./e2e

PLUGIN_TOOLCHAIN := campfire-plugin-toolchain:20.1.8

.PHONY: plugin-toolchain test-plugin-sdk
plugin-toolchain:
	@docker image inspect $(PLUGIN_TOOLCHAIN) >/dev/null 2>&1 || \
		printf '%s\n' 'FROM alpine:3.22' 'RUN apk add --no-cache clang20=20.1.8-r0 lld20=20.1.8-r0 zip=3.0-r13' | \
		docker build -t $(PLUGIN_TOOLCHAIN) -

# Both guest and host tests must consume this build, not an earlier package.
test-plugin-sdk: plugin-toolchain
	@set -eu; \
	mkdir -p .cache; \
	out=$$(mktemp -d "$$PWD/.cache/plugin-sdk.XXXXXX"); \
	trap 'rm -rf "$$out"' EXIT; \
	docker run --rm --network none --user "$$(id -u):$$(id -g)" \
		-v "$$PWD/plugins:/plugins:ro" -v "$$out:/out" $(PLUGIN_TOOLCHAIN) \
		/plugins/sdk/build.sh /plugins/telegram /out/telegram.campfire-plugin; \
	export CAMPFIRE_TELEGRAM_PACKAGE="$$out/telegram.campfire-plugin"; \
	node --test plugins/telegram/telegram.test.mjs; \
	go -C backend test -tags=pluginsdk -count=1 -run '^TestTelegramPackage$$' ./internal/campfire/plugins/runtime

# Requires an existing disposable PostgreSQL database with CREATE SCHEMA access.
test-postgres:
	@test -n "$$CAMPFIRE_TEST_POSTGRES" || (echo "Set CAMPFIRE_TEST_POSTGRES to a PostgreSQL test URL"; exit 1)
	go -C backend test -race -count=1 ./internal/campfire/database/repository

# Check frontend types, unit tests, and functional behavior.
test-frontend: typecheck-ui
	pnpm --dir web run typecheck:tests
	pnpm --dir e2e run typecheck:e2e
	pnpm --dir web run test

format: format-backend format-frontend

format-backend:
	gofmt -w backend

format-frontend:
	pnpm --dir web run format

format-check: format-check-backend format-check-frontend

format-check-backend:
	test -z "$$(gofmt -l backend)"

format-check-frontend:
	pnpm --dir web run format:check

lint: lint-backend lint-frontend

lint-backend: $(GOLANGCI_LINT)
	cd backend && $(GOLANGCI_LINT) run --config ../.golangci.yml ./...

lint-frontend:
	pnpm --dir web run lint

vet:
	go -C backend vet ./...

check: format-check vet lint test build

hooks:
	@bash -o pipefail -c 'curl -fsSL https://raw.githubusercontent.com/dougmaitelli/gh-actions/latest/install-hooks.sh | sh -s -- "make pre-push"'

pre-push:
	@set -e; \
	export GOTOOLCHAIN=go$$(awk '$$1 == "go" { print $$2; exit }' backend/go.mod); \
	goroot=$$(go env GOROOT); \
	PATH="$$goroot/bin:$$PATH" $(MAKE) format-check-backend vet lint-backend

tools: $(GOLANGCI_LINT)

$(GOLANGCI_LINT):
	GOBIN=$(CURDIR)/.bin go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)

dev:
	node scripts/dev.mjs

dev-mock:
	node scripts/dev.mjs --mock

.PHONY: dev-mock-reset
dev-mock-reset:
	node scripts/dev.mjs --mock --reset

dev-ui:
	pnpm --dir web run dev

preview:
	pnpm --dir web run preview

.PHONY: test-e2e screenshots
test-e2e:
	sh e2e/scripts/docker.sh

screenshots:
	sh e2e/scripts/docker.sh --update-snapshots

.PHONY: dependencies-docs docs-dev docs-check docs-build docs-preview
dependencies-docs:
	pnpm --dir docs install --frozen-lockfile

docs-dev:
	pnpm --dir docs run dev

docs-check:
	pnpm --dir docs run check

docs-build:
	pnpm --dir docs run build

docs-preview:
	pnpm --dir docs run preview
