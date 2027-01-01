ROOT := ../..
RENDER := cd $(ROOT) && go run ./deploy/gateway/tools/render
HAMRAVESH_OUTPUT := deploy/gateway/hamravesh/envoy/envoy.yaml
LOCAL_OUTPUT := deploy/gateway/local/envoy/envoy.yaml

.PHONY: render render-hamravesh render-local check check-local test test-subject-jwt validate validate-local
render: render-hamravesh render-local

render-hamravesh:
	$(RENDER) -env hamravesh -out $(HAMRAVESH_OUTPUT)

render-local:
	$(RENDER) -env local -out $(LOCAL_OUTPUT)

check:
	$(RENDER) -check -env hamravesh -out $(HAMRAVESH_OUTPUT)
	$(RENDER) -check -env local -out $(LOCAL_OUTPUT)

check-local:
	$(RENDER) -check -env local -out $(LOCAL_OUTPUT)

test:
	cd $(ROOT) && go test ./deploy/gateway/tools/render

test-subject-jwt: check
	bash $(ROOT)/scripts/test/gateway-subject/run_payment_link_jwt.sh

validate: check
	bash tools/validate.sh "$(if $(CONFIG),$(CONFIG),hamravesh/envoy/envoy.yaml)"

validate-local: check-local
	bash tools/validate.sh "$(if $(CONFIG),$(CONFIG),local/envoy/envoy.yaml)"
