# dpay Grafana — Loki and Tempo datasource provisioning baked in.
#
#   docker build -t registry.hamdocker.ir/parstis-technology/dpay-grafana:v0.1.1 \
#     -f deploy/infrastructure/hamravesh/grafana/Dockerfile deploy/infrastructure/hamravesh/grafana
FROM docker.arvancloud.ir/grafana/grafana:13.3.2

COPY --chown=root:root --chmod=755 provisioning /etc/grafana/provisioning
COPY --chown=root:root --chmod=755 entrypoint.sh /entrypoint.sh

USER grafana

ENTRYPOINT ["/entrypoint.sh"]
