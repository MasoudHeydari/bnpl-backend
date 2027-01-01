#!/bin/sh
# Periodic rotation under supervision, on the same persistent disk as Envoy.
set -eu

[ "${EDGE_LOGGING_AVAILABLE:-1}" = 1 ] || exit 0

interval="${LOGROTATE_CHECK_INTERVAL_SECONDS:-60}"
configuration="${LOGROTATE_CONF:-/etc/envoy/logging/logrotate.conf}"
state="${LOGROTATE_STATE:-/var/log/services/logrotate/status}"

case "$interval" in
	*[!0-9]*)
		echo '[rotate-logs] LOGROTATE_CHECK_INTERVAL_SECONDS must be a positive whole number' >&2
		exit 2
		;;
esac
if ! [ "$interval" -gt 0 ] 2>/dev/null; then
	echo '[rotate-logs] LOGROTATE_CHECK_INTERVAL_SECONDS must be a positive whole number' >&2
	exit 2
fi

mkdir -p "$(dirname "$state")"
while true; do
	if ! logrotate -s "$state" "$configuration"; then
		echo '[rotate-logs] logrotate exited non-zero; will retry' >&2
	fi
	sleep "$interval"
done
