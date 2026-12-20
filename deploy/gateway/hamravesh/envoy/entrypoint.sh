#!/bin/sh
set -eu
: "${GATEWAY_TRUST_PROOF:?required}"
: "${IDENTITY_ACCESS_JWT_ISSUER:?required}"
: "${IDENTITY_ACCESS_JWT_AUDIENCE:?required}"
escape_sed() { printf '%s' "$1" | sed 's/[\\&|]/\\&/g'; }
body_log_path="${ENVOY_DEV_LOG_BODY_PATH:-}"
case "$body_log_path" in
  ''|off|'*') ;;
  /*)
    case "$body_log_path" in
      *[!A-Za-z0-9_./-]*|*//*) echo 'Invalid ENVOY_DEV_LOG_BODY_PATH' >&2; exit 1 ;;
    esac
    ;;
  *) echo 'ENVOY_DEV_LOG_BODY_PATH must be *, off, or an absolute path' >&2; exit 1 ;;
esac
umask 077
runtime_config="${ENVOY_RUNTIME_CONFIG:-/tmp/dpay-envoy.yaml}"
sed \
  -e "s|__DPAY_DEV_LOG_BODY_PATH__|$body_log_path|g" \
  -e "s|__DPAY_GATEWAY_TRUST_PROOF__|$(escape_sed "$GATEWAY_TRUST_PROOF")|g" \
  -e "s|__DPAY_JWT_ISSUER__|$(escape_sed "$IDENTITY_ACCESS_JWT_ISSUER")|g" \
  -e "s|__DPAY_JWT_AUDIENCE__|$(escape_sed "$IDENTITY_ACCESS_JWT_AUDIENCE")|g" \
  /etc/envoy/envoy.template.yaml > "$runtime_config"
exec envoy -c "$runtime_config" --log-level "${ENVOY_LOG_LEVEL:-info}" "$@"
