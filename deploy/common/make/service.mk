# Common local image lifecycle. Run via make -C <service>.
.DEFAULT_GOAL := image
include .env

.env:
	@umask 077; cp -n .env.example .env

.PHONY: env image print-image

env:
	@sed -n 's/^\([A-Za-z_][A-Za-z0-9_]*\)=.*/\1=<redacted>/p' .env

image:
	docker build --pull --build-arg BASE_IMAGE="$($(BASE_VARIABLE))" $(if $(ALPINE_VARIABLE),--build-arg ALPINE_IMAGE="$($(ALPINE_VARIABLE))") -t "$($(IMAGE_VARIABLE))" -f Dockerfile "$(BUILD_CONTEXT)"

print-image:
	@printf '%s\n' "$($(IMAGE_VARIABLE))"
