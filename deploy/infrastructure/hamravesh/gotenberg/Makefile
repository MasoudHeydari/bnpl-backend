# Build / push the dpay Gotenberg image (Vazirmatn baked in).
#
#   make image
#   make image TAG=v0.1.0
#   make push-to-hamravesh TAG=v0.1.0
#
# image and push are separate: push never rebuilds.
# Fonts are synced from the Go-embedded OFL assets before each image build.

TAG ?= v0.1.0
IMAGE_NAME ?= dpay-gotenberg
REGISTRY ?= registry.hamdocker.ir
REGISTRY_NAMESPACE ?= parstis-technology
IMAGE_REPO ?= $(REGISTRY)/$(REGISTRY_NAMESPACE)/$(IMAGE_NAME)
LOCAL_IMAGE ?= $(IMAGE_NAME):$(TAG)
REMOTE_IMAGE ?= $(IMAGE_REPO):$(TAG)
BASE_IMAGE ?= docker.arvancloud.ir/gotenberg/gotenberg:8.20.1
FONT_SRC := $(abspath ../../../../pkg/adapter/infrastructure/pdf/fonts)

.PHONY: help sync-fonts image tag push push-to-hamravesh print-image

help:
	@printf '%s\n' \
		'Targets:' \
		'  make image              Sync fonts, build local + tag remote name' \
		'  make tag                Retag LOCAL_IMAGE -> REMOTE_IMAGE' \
		'  make push               Push LOCAL_IMAGE only (no rebuild)' \
		'  make push-to-hamravesh  Push REMOTE_IMAGE only (no rebuild)' \
		'  make print-image        Show resolved image names' \
		'' \
		'Override: TAG IMAGE_NAME REGISTRY REGISTRY_NAMESPACE IMAGE_REPO BASE_IMAGE'

print-image:
	@printf 'LOCAL_IMAGE=%s\nREMOTE_IMAGE=%s\n' "$(LOCAL_IMAGE)" "$(REMOTE_IMAGE)"

sync-fonts:
	@mkdir -p fonts
	@cp -f "$(FONT_SRC)/Vazirmatn-Regular.ttf" fonts/Vazirmatn-Regular.ttf
	@cp -f "$(FONT_SRC)/Vazirmatn-Bold.ttf" fonts/Vazirmatn-Bold.ttf
	@cp -f "$(FONT_SRC)/OFL.txt" fonts/OFL.txt

image: sync-fonts
	docker build --build-arg BASE_IMAGE="$(BASE_IMAGE)" -t "$(LOCAL_IMAGE)" -f Dockerfile .
	docker tag "$(LOCAL_IMAGE)" "$(REMOTE_IMAGE)"

tag:
	docker tag "$(LOCAL_IMAGE)" "$(REMOTE_IMAGE)"

push:
	docker push "$(LOCAL_IMAGE)"

push-to-hamravesh:
	docker push "$(REMOTE_IMAGE)"
