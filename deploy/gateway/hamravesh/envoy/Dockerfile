FROM docker.arvancloud.ir/envoyproxy/envoy:v1.40.2 AS runtime
USER root
ARG ENVOY_CONFIG_SOURCE=envoy.yaml
COPY ${ENVOY_CONFIG_SOURCE} /etc/envoy/envoy.template.yaml
COPY entrypoint.sh /usr/local/bin/dpay-envoy-entrypoint.sh
COPY certs/tls.crt /etc/envoy/certs/tls.crt
COPY certs/tls.key /etc/envoy/certs/tls.key
RUN chmod 644 /etc/envoy/envoy.template.yaml /etc/envoy/certs/tls.crt \
    && chmod 600 /etc/envoy/certs/tls.key \
    && chmod 755 /usr/local/bin/dpay-envoy-entrypoint.sh
CMD ["/bin/sh", "/usr/local/bin/dpay-envoy-entrypoint.sh"]

# Matches the BNPL Edge Alloy and Central Alloy image. This branch is built
# only for Hamravesh Development; the final default stage remains plain Envoy.
FROM docker.arvancloud.ir/grafana/alloy:v1.22.0 AS alloy-binary

FROM runtime AS runtime-development-alloy
USER root
RUN sed -Ei '/^deb [^ ]+ [^ ]+ (restricted|multiverse)$/d; /^deb /s/ (restricted|multiverse)//g' /etc/apt/sources.list \
    && apt-get -o Acquire::Retries=2 -o Acquire::http::Timeout=25 update \
    && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
        ca-certificates libcap2-bin logrotate supervisor \
    && rm -rf /var/lib/apt/lists/* \
    && setcap cap_net_bind_service=+ep /usr/local/bin/envoy \
    && chown envoy:envoy /etc/envoy/certs/tls.key \
    && install -d -m 0750 -o envoy -g envoy /var/log/services
COPY --from=alloy-binary --chmod=755 /bin/alloy /usr/local/bin/alloy
COPY logging/config.alloy logging/logrotate.conf logging/supervisord.conf /etc/envoy/logging/
COPY logging/exit-on-envoy.py logging/run-supervisor.py logging/prepare-log-files.py /etc/envoy/logging/
COPY --chmod=755 logging/entrypoint-alloy.sh logging/run-alloy.sh logging/run-envoy.sh logging/rotate-logs.sh /etc/envoy/logging/
ENV TZ=UTC
STOPSIGNAL SIGTERM
# Root prepares the per-App mount and owns the Supervisor console plumbing.
# Every workload is started as envoy; only Envoy gets the low-port file capability.
ENTRYPOINT ["/etc/envoy/logging/entrypoint-alloy.sh"]
CMD []

FROM runtime
