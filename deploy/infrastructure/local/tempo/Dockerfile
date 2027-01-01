ARG BASE_IMAGE=docker.arvancloud.ir/grafana/tempo:3.1.0
ARG ALPINE_IMAGE=docker.arvancloud.ir/alpine:3.24.4
FROM ${BASE_IMAGE} AS tempo

FROM ${ALPINE_IMAGE}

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
