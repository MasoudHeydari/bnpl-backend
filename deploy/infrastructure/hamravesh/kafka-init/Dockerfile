FROM docker.arvancloud.ir/apache/kafka:4.4.0

ENV KAFKA_BOOTSTRAP_SERVER=kafka.parstis-technology-dpay-dev.svc:29092
COPY --chmod=755 common/kafka/init-topics.sh /opt/kafka/init-topics.sh
ENTRYPOINT ["/bin/bash", "/opt/kafka/init-topics.sh"]
