#!/bin/sh
# An unconfigured collector must not take the gateway down.
set -eu
if [ "${EDGE_LOGGING_AVAILABLE:-0}" != 1 ] || [ -z "${ALLOY_PUSH_URL:-}" ]; then
    echo "Edge Alloy is disabled: log storage or ALLOY_PUSH_URL is unavailable" >&2
    sleep 3
    exit 0
fi
exec /usr/local/bin/alloy run \
    --server.http.listen-addr=127.0.0.1:12345 \
    --storage.path=/var/log/services/alloy-data /etc/envoy/logging/config.alloy
