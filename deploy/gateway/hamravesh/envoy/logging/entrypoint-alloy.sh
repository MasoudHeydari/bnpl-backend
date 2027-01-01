#!/bin/sh
# Darkoob mounts an independent, initially root-owned disk for this App.
set -eu
umask 077

run_dir="$(mktemp -d /tmp/dpay-envoy.XXXXXX)"
export EDGE_RUN_DIR="$run_dir"
export ENVOY_RUNTIME_CONFIG="$run_dir/envoy.yaml"
prepare_log_disk() {
    for directory in /var/log/services /var/log/services/envoy /var/log/services/alloy-data /var/log/services/logrotate; do
        [ ! -L "$directory" ] && mkdir -p "$directory" || return 1
    done

    if [ "$(id -u)" -eq 0 ]; then
        chown -R --no-dereference envoy:envoy /var/log/services || return 1
        setpriv --reuid envoy --regid envoy --init-groups \
            /usr/bin/python3 -B /etc/envoy/logging/prepare-log-files.py
    else
        /usr/bin/python3 -B /etc/envoy/logging/prepare-log-files.py
    fi
}

if prepare_log_disk; then
    export EDGE_LOGGING_AVAILABLE=1
else
    echo "Envoy log disk unavailable; Edge logging is disabled, console logging remains" >&2
    export EDGE_LOGGING_AVAILABLE=0
fi

if [ "$(id -u)" -ne 0 ]; then
    echo "The Supervisor bootstrap requires root to open the container console" >&2
    exit 1
fi

chown envoy:envoy "$run_dir"
exec /usr/bin/python3 -B /etc/envoy/logging/run-supervisor.py
