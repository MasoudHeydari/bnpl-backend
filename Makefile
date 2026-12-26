# Application targets create .env from .env.example when missing.
# GNU Make rebuilds included makefiles using their rules below, then reloads them.
# The .env recipe preserves an existing file without overwriting local settings.
# Offline developer tools do not read or materialize runtime env.
ifneq ($(filter-out test-scripts sql-fmt sql-fmt-check install-sqlfluff install-rainfrog,$(or $(MAKECMDGOALS),all)),)
include deploy/.env
include .env
export
endif

.DEFAULT_GOAL := build-development

# -----------------------------------------------------------------------------
# Variables
# -----------------------------------------------------------------------------

# Application / image
APP_NAME := bnpl
ENTRYPOINT ?= deploy/bnpl/entrypoint.sh

# Protobuf layout
PROTO_DIR := proto
PROTO_GEN_DIR := gen/proto
PROTO_FILES := $(shell find $(PROTO_DIR) -name '*.proto')
# Preserve provider-owned options; remap paths identically for both Go plugins.
MERCHANT_REFERENCE_PROTO := parstis/merchant/reference/v1
MERCHANT_REFERENCE_GO := github.com/parstis/bnpl-backend/gen/proto/$(MERCHANT_REFERENCE_PROTO)
MERCHANT_REFERENCE_GO_MAPS := $(foreach f,merchant_reference merchant_legal_reference,M$(MERCHANT_REFERENCE_PROTO)/$(f).proto=$(MERCHANT_REFERENCE_GO))

# Tool versions / runners
GOLANGCI_LINT_VERSION ?= v2.12.2
MOCKERY_VERSION ?= v3.7.1
STATICCHECK_VERSION ?= 2025.1.1
SWAG_VERSION ?= v1.16.6
GOTESTSUM_VERSION ?= v1.13.0
GOTESTSUM ?= gotestsum
GOTESTSUM_FORMAT ?= pkgname
REVIVE_VERSION ?= v1.17.1
GOIMPORTS_VERSION ?= v0.44.0
SQLFLUFF_VERSION ?= 4.5.0
SQLFLUFF_VENV := $(CURDIR)/build/tools/sqlfluff/.venv
SQLFLUFF ?= $(if $(wildcard $(SQLFLUFF_VENV)/bin/sqlfluff),$(SQLFLUFF_VENV)/bin/sqlfluff,sqlfluff)
PROTOC_GEN_GO_VERSION ?= v1.36.11
PROTOC_GEN_GO_GRPC_VERSION ?= v1.6.2
# Swag OpenAPI generation
SWAG_ENTRYPOINT ?= main.go
SWAG_OUTPUT_DIR ?= gen/swagger
# Search the entrypoint tree plus all of ./pkg so REST DTOs and nested model/
# usecase schema types resolve without enumerating individual packages.
# Generated output under gen/ is outside this scope and is not scanned.
SWAG_SEARCH_DIRS ?= ./cmd/bnpl,./pkg

# Docker Compose / Podman for local infra and integration tests
DOCKER_HOST_PODMAN ?= unix://$(XDG_RUNTIME_DIR)/podman/podman.sock
# The integration harness and fixtures provide defaults after reading suite .env.
INTEGRATION_CONTAINER_ENGINE ?=
INTEGRATION_POSTGRES_IMAGE ?=
INTEGRATION_GOTENBERG_IMAGE ?=
INTEGRATION_TEST_ENV = $(if $(strip $(INTEGRATION_CONTAINER_ENGINE)),INTEGRATION_CONTAINER_ENGINE="$(INTEGRATION_CONTAINER_ENGINE)") \
  $(if $(strip $(INTEGRATION_POSTGRES_IMAGE)),INTEGRATION_POSTGRES_IMAGE="$(INTEGRATION_POSTGRES_IMAGE)") \
  $(if $(strip $(INTEGRATION_GOTENBERG_IMAGE)),INTEGRATION_GOTENBERG_IMAGE="$(INTEGRATION_GOTENBERG_IMAGE)")

.PHONY: all
all: build

FC_PAYOUT_READINESS_PROTO := parstis/financial/payoutdestination/v1/merchant_settlement_readiness.proto
FC_PAYOUT_READINESS_GO := github.com/parstis/bnpl-backend/gen/proto/parstis/financial/payoutdestination/v1
FC_COMMON_PROTO := parstis/financial/common/v1/common.proto
FC_BUSINESS_SETTLEMENT_PROTO := parstis/financial/businesssettlement/v1/business_settlement.proto
FC_POSITION_LOOKUP_PROTO := parstis/financial/businesssettlement/v1/settlement_position_lookup.proto
FC_PAYOUT_STATUS_PROTO := parstis/financial/businesssettlement/v1/settlement_payout_status.proto
FC_BUSINESS_SETTLEMENT_GO := github.com/parstis/bnpl-backend/gen/proto/parstis/financial/businesssettlement/v1
PROTO_GO_MAPS := $(MERCHANT_REFERENCE_GO_MAPS) M$(FC_PAYOUT_READINESS_PROTO)=$(FC_PAYOUT_READINESS_GO) \
  M$(FC_COMMON_PROTO)=github.com/parstis/bnpl-backend/gen/proto/parstis/financial/common/v1\;financialcommonv1 \
  M$(FC_BUSINESS_SETTLEMENT_PROTO)=$(FC_BUSINESS_SETTLEMENT_GO) \
  M$(FC_POSITION_LOOKUP_PROTO)=$(FC_BUSINESS_SETTLEMENT_GO) \
  M$(FC_PAYOUT_STATUS_PROTO)=$(FC_BUSINESS_SETTLEMENT_GO)

# -----------------------------------------------------------------------------
# Build / Run
# -----------------------------------------------------------------------------

GO_BUILD_TAGS := go_json nomsgpack
DEVELOPMENT_BUILD_TAGS := $(GO_BUILD_TAGS) development
PRODUCTION_BUILD_TAGS := $(GO_BUILD_TAGS) production

# Explicit package roots avoid accidental unreadable top-level directories
# (for example a leftover ./c) breaking `go test ./...` discovery.
GO_TEST_PACKAGES := ./cmd/... ./pkg/... ./internal/... ./gen/...

.PHONY: build
# Backwards-compatible local build. Production builds must always use build-production.
build: build-development

.PHONY: build-development
build-development: mkdir-bin
	CGO_ENABLED=0 GOPROXY=https://goproxy.io,direct go build \
		-tags="$(DEVELOPMENT_BUILD_TAGS)" \
		-trimpath \
		-ldflags='-s -w -extldflags "-static"' \
		-o build/bin/$(APP_NAME)-development ./cmd/bnpl
	@cp build/bin/$(APP_NAME)-development build/bin/$(APP_NAME)

.PHONY: build-production
build-production: mkdir-bin
	CGO_ENABLED=0 GOPROXY=https://goproxy.io,direct go build \
		-tags="$(PRODUCTION_BUILD_TAGS)" \
		-trimpath \
		-ldflags='-s -w -extldflags "-static"' \
		-o build/bin/$(APP_NAME)-production ./cmd/bnpl

.PHONY: run
# Local run always uses the development-capability binary.
run: build-development up
	@chmod +x $(ENTRYPOINT) && CONFIG_FILE="$(RUNTIME_CONFIG)" ./$(ENTRYPOINT)

# Compatibility aliases now invoke the separate database executable.
.PHONY: init-prod init-dev
init-prod: db-init-production
init-dev: db-init-development

# -----------------------------------------------------------------------------
# Test / Quality
# -----------------------------------------------------------------------------

# Normal/unit package tests (development build tags; no integration tag).
.PHONY: test
test:
	@$(GOTESTSUM) --format $(GOTESTSUM_FORMAT) -- -tags="$(DEVELOPMENT_BUILD_TAGS)" $(GO_TEST_PACKAGES)

# Offline Python tests and validation of all checked-in suite env examples.
.PHONY: test-scripts
test-scripts:
	@set -e; for suite in $$(find scripts/test -type f -name 'test_*.py' -exec dirname {} \; | sort -u); do \
		PYTHONPATH="$(CURDIR)/scripts/test" python3 -B -Werror -m unittest discover -s "$$suite"; \
	done

# Integration tests (development + integration tags). By default the runner
# creates and removes an isolated PostgreSQL container; it never uses bnpl-db.
# Set INTEGRATION_POSTGRES_MODE=external only for an explicitly disposable
# cluster with every required test variable configured.
.PHONY: test-integration
test-integration:
	@$(INTEGRATION_TEST_ENV) bash scripts/test/testing/run-integration-tests.sh \
		$(GOTESTSUM) --format $(GOTESTSUM_FORMAT) -- \
		-tags="$(DEVELOPMENT_BUILD_TAGS) integration" -count=1 -timeout=15m -p 1 $(GO_TEST_PACKAGES)

# Runs normal tests then integration tests sequentially. Fails if either fails.
.PHONY: test-all
test-all:
	@$(MAKE) test
	@$(MAKE) test-integration

.PHONY: test-e2e
test-e2e:
	@$(GOTESTSUM) --format $(GOTESTSUM_FORMAT) -- \
		-tags="$(DEVELOPMENT_BUILD_TAGS) e2e" -count=1 -timeout=15m -p 1 ./test/e2e

.PHONY: test-coverage
test-coverage:
	@$(GOTESTSUM) --format $(GOTESTSUM_FORMAT) -- \
		-tags="$(DEVELOPMENT_BUILD_TAGS)" -coverprofile=coverage.out -covermode=atomic $(GO_TEST_PACKAGES)
	@go tool cover -func=coverage.out

.PHONY: lint
lint:
	@golangci-lint run ./...

.PHONY: staticcheck
staticcheck:
	@staticcheck -tags="$(DEVELOPMENT_BUILD_TAGS)" ./...

.PHONY: revive
revive:
	@revive -formatter friendly ./...

.PHONY: tidy-imports
tidy-imports:
	@goimports -w ./cmd ./pkg ./internal ./test ./gen ./proto

# -----------------------------------------------------------------------------
# Code Generation
# -----------------------------------------------------------------------------

.PHONY: proto
proto: mkdir-gen
	@protoc \
		--proto_path=$(PROTO_DIR) \
		--proto_path=/usr/include \
		--go_out=$(PROTO_GEN_DIR) \
		--go_opt=paths=source_relative $(foreach m,$(PROTO_GO_MAPS),--go_opt=$(m)) \
		--go-grpc_out=$(PROTO_GEN_DIR) \
		--go-grpc_opt=paths=source_relative $(foreach m,$(PROTO_GO_MAPS),--go-grpc_opt=$(m)) \
		$(PROTO_FILES)

.PHONY: mock
mock:
	@mockery
	@mockery --config .mockery.production.yaml

# Keep Swaggo's renderer delimiters distinct from literal agreement templates in examples.
.PHONY: swagger
swagger:
	@mkdir -p $(SWAG_OUTPUT_DIR)
	@swag init \
		--generalInfo $(SWAG_ENTRYPOINT) \
		--dir $(SWAG_SEARCH_DIRS) \
		--output $(SWAG_OUTPUT_DIR) \
		--outputTypes go,json,yaml \
		--templateDelims '@SWAG{,}SWAG@' \
		--parseInternal \
		--packageName swagger

.PHONY: swagger-fmt
swagger-fmt:
	@swag fmt \
		--exclude gen/proto

# -----------------------------------------------------------------------------
# Docker / Local Infrastructure
# -----------------------------------------------------------------------------

# Local infrastructure lifecycle delegates to deployment ownership.
.PHONY: up down
up:
	$(MAKE) -C deploy local-up

down:
	$(MAKE) -C deploy local-down

# -----------------------------------------------------------------------------
# Setup / Tooling
# -----------------------------------------------------------------------------

.PHONY: install-tools
install-tools: install-golangci-lint install-staticcheck install-revive install-goimports install-mockery install-proto-tools install-swag install-gotestsum install-hooks install-shfmt install-sqlfluff install-rainfrog

.PHONY: install-golangci-lint
install-golangci-lint:
	@curl -sSfL https://golangci-lint.run/install.sh | sh -s -- -b $$(go env GOPATH)/bin $(GOLANGCI_LINT_VERSION)

.PHONY: install-staticcheck
install-staticcheck:
	@GOTOOLCHAIN=local go install honnef.co/go/tools/cmd/staticcheck@$(STATICCHECK_VERSION)

.PHONY: install-revive
install-revive:
	@GOTOOLCHAIN=local go install github.com/mgechev/revive@$(REVIVE_VERSION)

.PHONY: install-goimports
install-goimports:
	@GOTOOLCHAIN=local go install golang.org/x/tools/cmd/goimports@$(GOIMPORTS_VERSION)

.PHONY: install-mockery
install-mockery:
	@GOTOOLCHAIN=local go install github.com/vektra/mockery/v3@$(MOCKERY_VERSION)

.PHONY: install-proto-tools
install-proto-tools:
	@GOTOOLCHAIN=local go install google.golang.org/protobuf/cmd/protoc-gen-go@$(PROTOC_GEN_GO_VERSION)
	@GOTOOLCHAIN=local go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@$(PROTOC_GEN_GO_GRPC_VERSION)

.PHONY: install-swag
install-swag:
	@GOTOOLCHAIN=local go install github.com/swaggo/swag/cmd/swag@$(SWAG_VERSION)

.PHONY: install-gotestsum
install-gotestsum:
	@GOTOOLCHAIN=local go install gotest.tools/gotestsum@$(GOTESTSUM_VERSION)

.PHONY: upgrade-dependencies
upgrade-dependencies:
	@go get -v -u ./...
	@go mod tidy

.PHONY: link-migrations
link-migrations:
	@mkdir -p assets/db/init
	@ln -sf ../../../pkg/adapter/db/postgres/migrationsrp/000_dev.sql assets/db/init/000_dev.sql
	@ln -sf ../../../pkg/adapter/db/postgres/migrationsrp/000_prod.sql assets/db/init/000_prod.sql
	@ln -sf ../../../pkg/adapter/db/postgres/migrationsrp/000_schema.sql assets/db/init/000_schema.sql
	@echo "Symbolic links created successfully"

.PHONY: install-hooks
install-hooks:
	@if [ "$$(git config --local --get core.hooksPath || true)" = .githooks ] && [ -x .githooks/pre-commit ]; then \
		echo "Git hooks already configured."; \
	else \
		chmod +x .githooks/pre-commit; \
		if [ "$$(git config --local --get core.hooksPath || true)" != .githooks ]; then git config --local core.hooksPath .githooks; fi; \
		echo "Git hooks installed successfully."; \
	fi

.PHONY: install-sqlfluff
install-sqlfluff:
	@python3 -m venv "$(SQLFLUFF_VENV)"
	@"$(SQLFLUFF_VENV)/bin/python" -m pip install "sqlfluff==$(SQLFLUFF_VERSION)"

.PHONY: install-rainfrog
install-rainfrog:
	@python3 scripts/verification/rainfrog.py install

.PHONY: db-connect connect-db
db-connect:
	@python3 scripts/verification/rainfrog.py connect

connect-db: db-connect

.PHONY: install-shfmt
install-shfmt:
	@go install mvdan.cc/sh/v3/cmd/shfmt@latest

# -----------------------------------------------------------------------------
# Environment / Directories / Cleanup
# -----------------------------------------------------------------------------

.PHONY: env
env:
	@sed -n 's/^\([A-Za-z_][A-Za-z0-9_]*\)=.*/\1=<redacted>/p' .env

.env: .env.example
	@if [ -f .env ]; then \
		echo ".env already exists, skipping creation."; \
	else \
		# Drop both comments and blank lines when materializing .env.example. \
		grep -v '^#' .env.example | grep -v '^[[:space:]]*$$' > .env; \
		echo ".env created from .env.example"; \
	fi

deploy/.env:
	@umask 077; cp -n deploy/.env.example deploy/.env

doc/collections/http-client.env.json: doc/collections/http-client.env.json.example
	@if [ -f doc/collections/http-client.env.json ]; then \
		echo "doc/collections/http-client.env.json already exists, skipping creation."; \
	else \
		cp doc/collections/http-client.env.json.example doc/collections/http-client.env.json; \
		echo "doc/collections/http-client.env.json created from example."; \
	fi

.PHONY: http-client-env
http-client-env: doc/collections/http-client.env.json

.PHONY: mkdir
mkdir: mkdir-bin mkdir-gen

.PHONY: mkdir-bin
mkdir-bin:
	@mkdir -p build/bin

.PHONY: mkdir-gen
mkdir-gen:
	@mkdir -p $(PROTO_GEN_DIR)

.PHONY: list-interfaces
list-interfaces:
	@path=$(if $(ARGS),$(ARGS),pkg/core); \
	if [ ! -d "$$path" ]; then \
	   echo "❌ Error: Directory '$$path' does not exist"; \
	   exit 1; \
	fi; \
	echo "🔍 Scanning interfaces in $$path..."; \
	echo; \
	found=0; \
	for dir in "$$path" "$$path"/*/; do \
	   if [ -d "$$dir" ]; then \
	      name=$$(basename "$$dir"); \
	      interfaces=$$(grep -rn "type.*interface {" "$$dir" --include="*.go" 2>/dev/null | awk '{print $$2}' | sort -u); \
	      if [ ! -z "$$interfaces" ]; then \
	         found=1; \
	         count=$$(echo "$$interfaces" | wc -l); \
	         echo "📂 $$name/ ($$count interfaces)"; \
	         echo "$$interfaces" | while read iface; do \
	            echo "   ├── $$iface"; \
	         done; \
	         echo; \
	      fi; \
	   fi; \
	done; \
	if [ $$found -eq 0 ]; then \
	   echo "ℹ️  No interfaces found in $$path"; \
	fi

.PHONY: clean
clean:
	@rm -f ./build/bin/$(APP_NAME) ./build/bin/$(APP_NAME)-development ./build/bin/$(APP_NAME)-production ./build/bin/bnpl-dbadmin-development ./build/bin/bnpl-dbadmin-production coverage.out

# Runtime and DB Admin configs are separate; CLI --config can override them.
CONFIG ?= configs/dbadmin.yaml
RUNTIME_CONFIG ?= configs/runtime.yaml

# -----------------------------------------------------------------------------
# DB Admin binaries
# -----------------------------------------------------------------------------

.PHONY: build-dbadmin-development
build-dbadmin-development: mkdir-bin
	CGO_ENABLED=0 go build -tags="$(DEVELOPMENT_BUILD_TAGS)" -trimpath \
		-ldflags='-s -w -extldflags "-static"' \
		-o build/bin/bnpl-dbadmin-development ./cmd/bnpl-dbadmin

.PHONY: build-dbadmin-production
build-dbadmin-production: mkdir-bin
	CGO_ENABLED=0 go build -tags="$(PRODUCTION_BUILD_TAGS)" -trimpath \
		-ldflags='-s -w -extldflags "-static"' \
		-o build/bin/bnpl-dbadmin-production ./cmd/bnpl-dbadmin

# -----------------------------------------------------------------------------
# Database lifecycle (the Runtime executable never performs DDL)
# -----------------------------------------------------------------------------

.PHONY: db-init-development
db-init-development: build-dbadmin-development
	@./build/bin/bnpl-dbadmin-development --config "$(CONFIG)" db init-dev

.PHONY: db-init-production
db-init-production: build-dbadmin-production
	@./build/bin/bnpl-dbadmin-production --config "$(CONFIG)" db init-prod

.PHONY: db-migrate-development
db-migrate-development: build-dbadmin-development
	@./build/bin/bnpl-dbadmin-development --config "$(CONFIG)" db migrate

.PHONY: db-migrate-production
db-migrate-production: build-dbadmin-production
	@./build/bin/bnpl-dbadmin-production --config "$(CONFIG)" db migrate

.PHONY: db-invariants-list db-privileges-list
db-invariants-list:
	@go run -tags="$(DEVELOPMENT_BUILD_TAGS)" ./cmd/bnpl-dbadmin db invariants list

db-privileges-list:
	@go run -tags="$(DEVELOPMENT_BUILD_TAGS)" ./cmd/bnpl-dbadmin db privileges list

.PHONY: db-invariants-verify-development
db-invariants-verify-development: build-dbadmin-development
	@./build/bin/bnpl-dbadmin-development --config "$(CONFIG)" db invariants verify

.PHONY: db-invariants-verify-production
db-invariants-verify-production: build-dbadmin-production
	@./build/bin/bnpl-dbadmin-production --config "$(CONFIG)" db invariants verify

.PHONY: db-privileges-verify-development
db-privileges-verify-development: build-dbadmin-development
	@./build/bin/bnpl-dbadmin-development --config "$(CONFIG)" db privileges verify

.PHONY: db-privileges-verify-production
db-privileges-verify-production: build-dbadmin-production
	@./build/bin/bnpl-dbadmin-production --config "$(CONFIG)" db privileges verify

.PHONY: db-invariants-verify db-invariants-test
db-invariants-verify: db-invariants-verify-development
db-invariants-test:
	@go test -count=1 -race -tags '$(DEVELOPMENT_BUILD_TAGS) integration' ./pkg/adapter/db/postgres/invariants/...

# -----------------------------------------------------------------------------
# Verification of the two executable/image security boundaries
# -----------------------------------------------------------------------------

.PHONY: verify-entrypoint-boundaries
verify-entrypoint-boundaries: build-development build-production build-dbadmin-development build-dbadmin-production
	@sh scripts/verification/verify-entrypoint-boundaries.sh

.PHONY: verify-docker-boundaries
verify-docker-boundaries:
	$(MAKE) -C deploy/bnpl/local verify-docker-boundaries

# -----------------------------------------------------------------------------
# SQLFluff formats PostgreSQL source files only, not Go strings or symlinks.
# SQL=file.sql selects one project file; omitted selects tracked SQL sources.
# -----------------------------------------------------------------------------

SQL ?=
SQL_FORMAT_COMMAND = python3 scripts/verification/format_sql.py --sqlfluff "$(SQLFLUFF)" \
  --expected-version "$(SQLFLUFF_VERSION)" $(if $(strip $(SQL)),--file "$(SQL)")

.PHONY: sql-fmt
sql-fmt:
	@$(SQL_FORMAT_COMMAND)

.PHONY: sql-fmt-check
sql-fmt-check:
	@$(SQL_FORMAT_COMMAND) --check

# -----------------------------------------------------------------------------
# Shell formatting: shfmt is an external developer tool (see README).
# It formats all *.sh files in ./scripts directory.
# -----------------------------------------------------------------------------

.PHONY: shell-fmt
shell-fmt:
	@shfmt -l -w ./scripts
