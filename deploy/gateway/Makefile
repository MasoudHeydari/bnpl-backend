ROOT := ../..
RENDER := cd $(ROOT) && go run ./deploy/gateway/tools/render
HAMRAVESH_OUTPUT := deploy/gateway/hamravesh/envoy/envoy.yaml

.PHONY: render render-hamravesh check test validate
render: render-hamravesh

render-hamravesh:
	$(RENDER) -env hamravesh -out $(HAMRAVESH_OUTPUT)

check:
	$(RENDER) -check -env hamravesh -out $(HAMRAVESH_OUTPUT)

test:
	cd $(ROOT) && go test ./deploy/gateway/tools/render

validate: check
	bash tools/validate.sh "$(if $(CONFIG),$(CONFIG),hamravesh/envoy/envoy.yaml)"
