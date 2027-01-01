# Included by both environment-specific envoy/Makefiles.
GATEWAY_TOOLS := ../../tools
GATEWAY_ROOT := $(abspath ../../../..)
GATEWAY_ENV_FILE ?= $(abspath ../.env)
EFFECTIVE_ENVOY_YAML ?= $(abspath .envoy-effective.yaml)

.PHONY: gateway-env render render-config validate-config

gateway-env:
	@if [ ! -e "$(GATEWAY_ENV_FILE)" ]; then umask 077; set -C; cat ../.env.example > "$(GATEWAY_ENV_FILE)"; fi

render-config: render

render: gateway-env
	cd "$(GATEWAY_ROOT)" && go run ./deploy/gateway/tools/render -env "$(GATEWAY_ENVIRONMENT)" \
		-env-file "$(GATEWAY_ENV_FILE)" -out "$(EFFECTIVE_ENVOY_YAML)"

validate-config: render
	bash "$(GATEWAY_TOOLS)/validate.sh" "$(EFFECTIVE_ENVOY_YAML)"
