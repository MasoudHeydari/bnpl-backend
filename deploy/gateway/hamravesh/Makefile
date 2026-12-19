# Gateway image (Envoy). Build context is ./envoy.
#
#   make image
#   make push-to-hamravesh
#   make image TAG=v0.1.1
#   make image-alloy
#   make push-alloy-to-hamravesh

.PHONY: help image tag push push-to-hamravesh print-image \
	image-alloy tag-alloy push-alloy push-alloy-to-hamravesh print-alloy-image

.PHONY: gateway-env render validate-config
gateway-env render validate-config:
	$(MAKE) -C envoy $@

help:
	@$(MAKE) -C envoy help

image:
	$(MAKE) -C envoy image

tag:
	$(MAKE) -C envoy tag

push:
	$(MAKE) -C envoy push

push-to-hamravesh:
	$(MAKE) -C envoy push-to-hamravesh

print-image:
	$(MAKE) -C envoy print-image

image-alloy:
	$(MAKE) -C envoy image-alloy

tag-alloy:
	$(MAKE) -C envoy tag-alloy

push-alloy:
	$(MAKE) -C envoy push-alloy

push-alloy-to-hamravesh:
	$(MAKE) -C envoy push-alloy-to-hamravesh

print-alloy-image:
	$(MAKE) -C envoy print-alloy-image
