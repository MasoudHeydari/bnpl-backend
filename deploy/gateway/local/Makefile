# Envoy configuration and image for the Local stack.
.DEFAULT_GOAL := help

.PHONY: help gateway-env render validate-config image print-image
help:
	@printf '%s\n' 'render            Render Local Envoy configuration' \
		'validate-config   Validate the rendered configuration in isolation' \
		'image             Render and build the Local image' \
		'print-image       Show the configured Local image name'

gateway-env render validate-config image print-image:
	$(MAKE) -C envoy $@
