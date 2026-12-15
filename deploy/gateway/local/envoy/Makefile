IMAGE_VARIABLE := ENVOY_LOCAL_IMAGE
BASE_VARIABLE := ENVOY_BASE_IMAGE
BUILD_CONTEXT := .
include ../../../common/make/service.mk

.PHONY: render-local
image: render-local

render-local:
	$(MAKE) -C ../.. render-local
