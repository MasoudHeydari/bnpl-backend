ARG BASE_IMAGE=docker.arvancloud.ir/envoyproxy/envoy:v1.40.2
FROM ${BASE_IMAGE}
COPY --chmod=644 config.yaml /etc/envoy/envoy.template.yaml
COPY --chmod=755 entrypoint.sh /usr/local/bin/local-envoy-entrypoint
ENTRYPOINT ["/usr/local/bin/local-envoy-entrypoint"]
