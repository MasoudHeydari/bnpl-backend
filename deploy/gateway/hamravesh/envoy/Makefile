
# Usage:
#   make image
#   make image TAG=v0.1.1
#   make validate
#   make validate TAG=v0.1.2
#   make push-to-hamravesh TAG=v0.1.0
#   make image-alloy
#   make push-alloy-to-hamravesh
#
# image and push are separate: push never rebuilds.

TAG ?= v0.1.2
IMAGE_NAME ?= dpay-envoy
REGISTRY ?= registry.hamdocker.ir
REGISTRY_NAMESPACE ?= parstis-technology
IMAGE_REPO ?= $(REGISTRY)/$(REGISTRY_NAMESPACE)/$(IMAGE_NAME)
LOCAL_IMAGE ?= $(IMAGE_NAME):$(TAG)
REMOTE_IMAGE ?= $(IMAGE_REPO):$(TAG)

ALLOY_TAG ?= $(TAG)-development-alloy
LOCAL_ALLOY_IMAGE ?= $(IMAGE_NAME):$(ALLOY_TAG)
REMOTE_ALLOY_IMAGE ?= $(IMAGE_REPO):$(ALLOY_TAG)

ENVOY_CONFIG ?= /etc/envoy/envoy.yaml

.PHONY: help image tag validate push push-to-hamravesh print-image \
	image-alloy tag-alloy push-alloy push-alloy-to-hamravesh print-alloy-image

help:
	@printf '%s\n' \
		'Targets:' \
		'  make image              Build local + tag remote name' \
		'  make tag                Retag LOCAL_IMAGE -> REMOTE_IMAGE' \
		'  make validate           Validate Envoy configuration' \
		'  make push               Push LOCAL_IMAGE only (no rebuild)' \
		'  make push-to-hamravesh  Push REMOTE_IMAGE only (no rebuild)' \
		'  make print-image        Show resolved image names' \
		'' \
		'Hamravesh Dev only:' \
		'  make image-alloy           Build and tag runtime-development-alloy' \
		'  make tag-alloy             Retag LOCAL_ALLOY_IMAGE -> REMOTE_ALLOY_IMAGE' \
		'  make push-alloy            Push LOCAL_ALLOY_IMAGE only (no rebuild)' \
		'  make push-alloy-to-hamravesh Push REMOTE_ALLOY_IMAGE only (no rebuild)' \
		'  make print-alloy-image     Show resolved Dev Alloy image names' \
		'' \
		'Override: TAG ALLOY_TAG IMAGE_NAME REGISTRY REGISTRY_NAMESPACE IMAGE_REPO ENVOY_CONFIG'

print-image:
	@printf 'LOCAL_IMAGE=%s\nREMOTE_IMAGE=%s\n' "$(LOCAL_IMAGE)" "$(REMOTE_IMAGE)"

print-alloy-image:
	@printf 'LOCAL_ALLOY_IMAGE=%s\nREMOTE_ALLOY_IMAGE=%s\n' "$(LOCAL_ALLOY_IMAGE)" "$(REMOTE_ALLOY_IMAGE)"

image: gateway-env
	@test -f certs/tls.crt || (echo "missing certs/tls.crt" >&2; exit 1)
	@test -f certs/tls.key || (echo "missing certs/tls.key" >&2; exit 1)
	bash "$(GATEWAY_TOOLS)/build-image.sh" hamravesh "$(GATEWAY_ENV_FILE)" -t "$(LOCAL_IMAGE)"
	docker tag "$(LOCAL_IMAGE)" "$(REMOTE_IMAGE)"

tag:
	docker tag "$(LOCAL_IMAGE)" "$(REMOTE_IMAGE)"

validate:
	docker run --rm \
		--entrypoint envoy \
		"$(LOCAL_IMAGE)" \
		--mode validate \
		--config-path "$(ENVOY_CONFIG)"

push:
	docker push "$(LOCAL_IMAGE)"

push-to-hamravesh:
	docker push "$(REMOTE_IMAGE)"

image-alloy: gateway-env
	@test -f certs/tls.crt || (echo "missing certs/tls.crt" >&2; exit 1)
	@test -f certs/tls.key || (echo "missing certs/tls.key" >&2; exit 1)
	bash "$(GATEWAY_TOOLS)/build-image.sh" hamravesh "$(GATEWAY_ENV_FILE)" --target runtime-development-alloy -t "$(LOCAL_ALLOY_IMAGE)"
	docker tag "$(LOCAL_ALLOY_IMAGE)" "$(REMOTE_ALLOY_IMAGE)"

tag-alloy:
	docker tag "$(LOCAL_ALLOY_IMAGE)" "$(REMOTE_ALLOY_IMAGE)"

push-alloy:
	docker push "$(LOCAL_ALLOY_IMAGE)"

push-alloy-to-hamravesh:
	docker push "$(REMOTE_ALLOY_IMAGE)"

GATEWAY_ENVIRONMENT := hamravesh
include ../../tools/image-env.mk
