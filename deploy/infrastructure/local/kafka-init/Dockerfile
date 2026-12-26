ARG BASE_IMAGE=docker.arvancloud.ir/apache/kafka:4.4.0
FROM ${BASE_IMAGE}
COPY --chmod=755 common/kafka/init-topics.sh /opt/kafka/init-topics.sh
ENTRYPOINT ["/bin/bash", "/opt/kafka/init-topics.sh"]
