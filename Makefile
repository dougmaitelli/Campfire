GOLANGCI_LINT_VERSION := v2.12.2
GOLANGCI_LINT ?= $(CURDIR)/.bin/golangci-lint
GOLANGCI_LINT_CACHE := $(CURDIR)/.cache/golangci-lint
export GOLANGCI_LINT_CACHE

# Freeze inputs before Make constructs any shell or prerequisite environment.
VERSION ?= dev
BUILD_DATE ?= unknown
override export VERSION := $(value VERSION)
override export BUILD_DATE := $(value BUILD_DATE)

# Let Make apply normal precedence: only command-line or -e overrides win.
BUILD_LDFLAGS := $(value BUILD_LDFLAGS)
ifeq ($(origin BUILD_LDFLAGS),file)
build_flags = flags=$$(sh scripts/build-ldflags.sh)
else
override export BUILD_LDFLAGS := $(value BUILD_LDFLAGS)
build_flags = flags="$$BUILD_LDFLAGS"
endif

ifeq ($(origin COMMIT),undefined)
COMMIT := $(shell git rev-parse HEAD 2>/dev/null || echo unknown)
endif
override export COMMIT := $(value COMMIT)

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
	$(build_flags) && \
	go -C backend build -tags production -buildvcs=false -trimpath -ldflags "$$flags" -o ../bin/campfire ./cmd/campfire && \
	go -C backend test -tags production -ldflags "$$flags" ./internal/campfire/webui ./internal/campfire/sparkbundle

build-spark:
	$(build_flags) && \
	go -C backend build -buildvcs=false -trimpath -ldflags "$$flags" -o ../bin/spark ./cmd/spark

.PHONY: build-spark-bundles
build-spark-bundles:
	bash scripts/build-spark-bundles.sh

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

# Test the standalone guest module against the panel without linking it into the app.
.PHONY: test-plugin-sdk
test-plugin-sdk:
	@set -eu; \
	mkdir -p .cache; \
	out=$$(mktemp -d "$$PWD/.cache/plugin-sdk.XXXXXX"); \
	trap 'rm -rf "$$out"' EXIT; \
	export CAMPFIRE_TELEGRAM_PACKAGE="$$out/telegram.campfire-plugin"; \
	export CAMPFIRE_BACKUP_PACKAGE="$$out/backup.campfire-plugin"; \
	export CAMPFIRE_DIGEST_PACKAGE="$$out/digest.campfire-plugin"; \
	export CAMPFIRE_CLUB_PACKAGE="$$out/club.campfire-plugin"; \
	plugins/build.sh plugins/examples/telegram "$$CAMPFIRE_TELEGRAM_PACKAGE"; \
	plugins/build.sh plugins/examples/backup "$$CAMPFIRE_BACKUP_PACKAGE"; \
	plugins/build.sh plugins/examples/digest "$$CAMPFIRE_DIGEST_PACKAGE"; \
	plugins/build.sh plugins/examples/club "$$CAMPFIRE_CLUB_PACKAGE"; \
	node --test plugins/examples/telegram/telegram.test.mjs; \
	go -C backend test -tags=pluginsdk -count=1 -run '^Test(Telegram|Backup|Digest|Club)Package$$' ./internal/campfire/plugins/runtime

# Requires an existing disposable PostgreSQL database with CREATE SCHEMA access.
test-postgres:
	@test -n "$$CAMPFIRE_TEST_POSTGRES" || (echo "Set CAMPFIRE_TEST_POSTGRES to a PostgreSQL test URL"; exit 1)
	go -C backend test -race -count=1 -v ./internal/campfire/database ./internal/campfire/database/repository

# Check frontend types, unit tests, and functional behavior.
test-frontend: typecheck-ui
	pnpm --dir web run typecheck:tests
	pnpm --dir e2e run typecheck:e2e
	pnpm --dir web run test

format: format-backend format-frontend

format-backend:
	gofmt -w backend plugins

format-frontend:
	pnpm --dir web run format

format-check: format-check-backend format-check-frontend

format-check-backend:
	test -z "$$(gofmt -l backend plugins)"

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
