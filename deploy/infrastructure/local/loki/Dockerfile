ARG BASE_IMAGE=docker.arvancloud.ir/grafana/loki:3.7.11
ARG ALPINE_IMAGE=docker.arvancloud.ir/alpine:3.24.4
FROM ${BASE_IMAGE} AS loki

FROM ${ALPINE_IMAGE}

RUN apk add --no-cache ca-certificates \
	&& addgroup -g 10001 -S loki \
	&& adduser -u 10001 -S -G loki -H -s /sbin/nologin loki \
	&& mkdir -p /loki /etc/loki \
	&& chown -R loki:loki /loki /etc/loki

COPY --from=loki /usr/bin/loki /usr/bin/loki
COPY --chown=loki:loki config.yaml /etc/loki/config.yaml
COPY --chmod=755 entrypoint.sh /entrypoint.sh

USER loki

EXPOSE 3100

ENTRYPOINT ["/entrypoint.sh"]
