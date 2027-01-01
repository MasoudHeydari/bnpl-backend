.DEFAULT_GOAL := image
include .env

.env:
	@umask 077; cp -n .env.example .env

GATEWAY_ENVIRONMENT := local
include ../../tools/image-env.mk

.PHONY: env image print-image render-local
env:
	@sed -n 's/^\([A-Za-z_][A-Za-z0-9_]*\)=.*/\1=<redacted>/p' .env

image: gateway-env
	bash "$(GATEWAY_TOOLS)/build-image.sh" local "$(GATEWAY_ENV_FILE)" \
		--build-arg BASE_IMAGE="$(ENVOY_BASE_IMAGE)" -t "$(ENVOY_LOCAL_IMAGE)"

print-image:
	@printf '%s\n' "$(ENVOY_LOCAL_IMAGE)"

render-local: render
