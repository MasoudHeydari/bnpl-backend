# dpay Tempo — config + entrypoint baked in (Hamravesh rejects host bind mounts).
# Tempo 2.x configuration; do not switch to a 3.x image without migration.
# Upstream is distroless; copy the binary onto Alpine, as for Loki.
#
#   docker build -t registry.hamdocker.ir/parstis-technology/dpay-tempo:v0.1.1 \
#     -f deploy/infrastructure/hamravesh/tempo/Dockerfile deploy/infrastructure/hamravesh/tempo

FROM docker.arvancloud.ir/grafana/tempo:2.10.0 AS tempo

FROM docker.arvancloud.ir/alpine:3.23

RUN apk add --no-cache ca-certificates \
	&& addgroup -g 10001 -S tempo \
	&& adduser -u 10001 -S -G tempo -H -s /sbin/nologin tempo \
	&& mkdir -p /var/tempo /etc/tempo \
	&& chown -R tempo:tempo /var/tempo /etc/tempo

COPY --from=tempo /tempo /usr/bin/tempo
COPY --chown=tempo:tempo config.yaml /etc/tempo/config.yaml
COPY --chmod=755 entrypoint.sh /entrypoint.sh

USER tempo

EXPOSE 3200 4317

ENTRYPOINT ["/entrypoint.sh"]
