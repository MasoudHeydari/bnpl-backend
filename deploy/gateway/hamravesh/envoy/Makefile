
# Usage:
#   make image
#   make image TAG=v0.1.1
#   make validate
#   make validate TAG=v0.1.2
#   make push-to-hamravesh TAG=v0.1.0
#
# image and push are separate: push never rebuilds.

TAG ?= v0.1.2
IMAGE_NAME ?= dpay-envoy
REGISTRY ?= registry.hamdocker.ir
REGISTRY_NAMESPACE ?= parstis-technology
IMAGE_REPO ?= $(REGISTRY)/$(REGISTRY_NAMESPACE)/$(IMAGE_NAME)
LOCAL_IMAGE ?= $(IMAGE_NAME):$(TAG)
REMOTE_IMAGE ?= $(IMAGE_REPO):$(TAG)

ENVOY_CONFIG ?= /etc/envoy/envoy.yaml

.PHONY: help image tag validate push push-to-hamravesh print-image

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
		'Override: TAG IMAGE_NAME REGISTRY REGISTRY_NAMESPACE IMAGE_REPO ENVOY_CONFIG'

print-image:
	@printf 'LOCAL_IMAGE=%s\nREMOTE_IMAGE=%s\n' "$(LOCAL_IMAGE)" "$(REMOTE_IMAGE)"

image: render-config
	@test -f certs/tls.crt || (echo "missing certs/tls.crt" >&2; exit 1)
	@test -f certs/tls.key || (echo "missing certs/tls.key" >&2; exit 1)
	docker build -t "$(LOCAL_IMAGE)" -f Dockerfile .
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

.PHONY: render-config
render-config:
	$(MAKE) -C ../.. render-hamravesh
