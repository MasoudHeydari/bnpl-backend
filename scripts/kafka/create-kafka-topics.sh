#!/usr/bin/env bash

set -euo pipefail

# Kafka Topic Provisioning
#
# This script creates and verifies one or more Kafka topics.
# It is intended to be executed from within the Kafka container shell.
#
# Existing topics are skipped without modifying their configuration.
#
# Topic definition format:
#   "topic_name:partitions:replication_factor"

# Kafka broker configuration
BOOTSTRAP_SERVER="localhost:29092"
KAFKA_TOPICS="/opt/kafka/bin/kafka-topics.sh"

# Topics to provision
TOPICS=(
  "merchant.business.line.participation.requests.v1:3:1"
  # "example.events.v1:3:1"
  # "example.commands.v1:6:1"
)

# Create and verify each configured topic.
for TOPIC in "${TOPICS[@]}"; do
  IFS=':' read -r TOPIC_NAME PARTITIONS REPLICATION_FACTOR <<< "$TOPIC"

  echo "=================================================="
  echo "Provisioning topic: $TOPIC_NAME"
  echo "Partitions: $PARTITIONS"
  echo "Replication factor: $REPLICATION_FACTOR"
  echo "=================================================="

  # Create the topic if it does not already exist.
  "$KAFKA_TOPICS" \
    --bootstrap-server "$BOOTSTRAP_SERVER" \
    --create \
    --if-not-exists \
    --topic "$TOPIC_NAME" \
    --partitions "$PARTITIONS" \
    --replication-factor "$REPLICATION_FACTOR"

  # Describe the topic to verify its current configuration.
  "$KAFKA_TOPICS" \
    --bootstrap-server "$BOOTSTRAP_SERVER" \
    --describe \
    --topic "$TOPIC_NAME"

  echo
done

echo "All Kafka topics processed successfully."
