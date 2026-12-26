ARG BASE_IMAGE=docker.arvancloud.ir/grafana/alloy:v1.22.0
FROM ${BASE_IMAGE}
COPY --chmod=644 config.alloy /etc/alloy/config.alloy
ENTRYPOINT ["/bin/alloy"]
CMD ["run", "--server.http.listen-addr=0.0.0.0:3101", "--storage.path=/var/lib/alloy/data", "/etc/alloy/config.alloy"]
