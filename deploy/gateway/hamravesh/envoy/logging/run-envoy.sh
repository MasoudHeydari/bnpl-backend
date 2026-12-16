#!/bin/bash
# Keep the console and the dedicated Alloy files as independent destinations.
# GNU tee continues writing to the console if the file becomes unwritable.
set -u
umask 077

entrypoint=/usr/local/bin/dpay-envoy-entrypoint.sh
if [[ "${EDGE_LOGGING_AVAILABLE:-0}" != 1 ]]; then
    exec /bin/sh "$entrypoint" "$@"
fi

exec 3> >(tee --output-error=warn -a /var/log/services/envoy/access.log)
stdout_copy=$!
exec 4> >(tee --output-error=warn -a /var/log/services/envoy/runtime.log >&2 3>&-)
stderr_copy=$!

envoy_pid=
stopping=0
stop_envoy() {
    stopping=1
    if [[ -n "$envoy_pid" ]]; then
        kill -TERM "$envoy_pid" 2>/dev/null || true
    fi
}
trap stop_envoy TERM INT QUIT

/bin/sh "$entrypoint" "$@" >&3 2>&4 3>&- 4>&- &
envoy_pid=$!
# A signal may arrive before the child PID is assigned.
if (( stopping )); then
    stop_envoy
fi
exec 3>&- 4>&-

result=0
wait "$envoy_pid" || result=$?
# A trapped signal interrupts Bash's wait, not necessarily the child.
if (( result > 128 && stopping )); then
    result=0
    wait "$envoy_pid" || result=$?
fi
envoy_pid=
# Preserve Envoy's exit status; output failures must not crash the Gateway.
wait "$stdout_copy" || true
wait "$stderr_copy" || true
exit "$result"
