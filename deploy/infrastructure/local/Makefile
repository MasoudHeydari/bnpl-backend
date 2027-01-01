# Local stack orchestration.
# Build, initialization and runtime are intentionally independent.

.DEFAULT_GOAL := help

ROOT := $(abspath ../../..)
SHARED_ENV := $(ROOT)/deploy/.env
GATEWAY_ENV_FILE ?= $(ROOT)/deploy/gateway/local/.env
GATEWAY_ENV := $(abspath $(GATEWAY_ENV_FILE))

COMPOSE := docker compose \
	--project-directory "$(ROOT)" \
	--env-file "$(SHARED_ENV)" \
	--env-file "$(GATEWAY_ENV)" \
	-f "$(ROOT)/docker-compose.local.yml"

SERVICES := \
	postgres \
	kafka \
	kafka-init \
	redpanda-console \
	temporal \
	temporal-ui \
	loki \
	alloy \
	tempo \
	grafana \
	gotenberg \
	../../gateway/local/envoy

GRAFANA_PASSWORD_FILE := grafana/secrets/bnpl_loki_grafana_password

include $(SHARED_ENV)

$(SHARED_ENV):
	@umask 077; cp -n "$@.example" "$@"

.PHONY: help init prepare images up down config ps logs recreate
.PHONY: $(addprefix image-,$(SERVICES))

help:
	@printf '%s\n' \
		'init                  Initialize local runtime files' \
		'prepare               Prepare environment files' \
		'images                Build all local images' \
		'up                    Start local infrastructure' \
		'down                  Stop local infrastructure' \
		'config                Validate Compose configuration' \
		'ps                    List containers' \
		'logs SERVICE=...      Show service logs' \
		'recreate SERVICE=...  Recreate a service'

# Initialize missing environment files without overwriting existing ones.
prepare:
	$(MAKE) -s -C "$(ROOT)/deploy/gateway/local" gateway-env GATEWAY_ENV_FILE="$(GATEWAY_ENV)"
	@set -e; \
	for dir in $(SERVICES); do \
		$(MAKE) -s -C "$$dir" env >/dev/null; \
	done

# Initialize runtime directories and secrets without overwriting user data.
# Safe to run multiple times.
init: prepare
	@echo "Initializing Alloy log directories..."
	@set -eu; \
	cd alloy; \
	. ./.env; \
	mkdir -p -- \
		"$${IDENTITY_LOG_DIR:-./logs/identity-service}" \
		"$${MERCHANT_LOG_DIR:-./logs/merchant-service}" \
		"$${LOCATION_LOG_DIR:-./logs/location-service}" \
		"$${BNPL_LOG_DIR:-./logs/bnpl-service}" \
		"$${DOCUMENT_LOG_DIR:-./logs/document-service}" \
		"$${FINANCIAL_CORE_LOG_DIR:-./logs/financial-core-service}" \
		"$${CUSTOMER_LOG_DIR:-./logs/customer-service}" \
		"$${NOTIFICATION_LOG_DIR:-./logs/notification-service}"
	@echo "Initializing Grafana secrets..."
	@mkdir -p "$(dir $(GRAFANA_PASSWORD_FILE))"
	@if [ ! -e "$(GRAFANA_PASSWORD_FILE)" ]; then \
		(umask 022; set -C; \
		printf '%s' 'change-me-grafana-admin' > "$(GRAFANA_PASSWORD_FILE)") \
		|| exit 1; \
		echo "Grafana password file created."; \
	fi
	@echo "Local infrastructure initialized."

# Build all local images explicitly.
images: $(addprefix image-,$(SERVICES))

$(addprefix image-,$(SERVICES)): image-%:
	$(MAKE) -C "$*" image

# Start infrastructure using pre-built local images.
up: prepare
	$(COMPOSE) up -d --no-build --pull never

down: prepare
	$(COMPOSE) down

config: prepare
	$(COMPOSE) config --quiet

ps: prepare
	$(COMPOSE) ps -a

logs: prepare
	$(COMPOSE) logs $(SERVICE)

recreate: prepare
	@test -n "$(SERVICE)" || { \
		echo 'SERVICE is required' >&2; \
		exit 1; \
	}
	$(COMPOSE) up -d \
		--no-deps \
		--force-recreate \
		--no-build \
		--pull never \
		$(SERVICE)
