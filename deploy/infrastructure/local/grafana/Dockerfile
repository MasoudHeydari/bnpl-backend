ARG BASE_IMAGE=docker.arvancloud.ir/grafana/grafana:13.3.2
FROM ${BASE_IMAGE}
COPY --chown=root:root provisioning /etc/grafana/provisioning
USER grafana
