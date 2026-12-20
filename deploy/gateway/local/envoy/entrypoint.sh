#!/bin/sh
# Render only vetted scalar substitutions. Never print effective config.
set -eu
: "${GATEWAY_TRUST_PROOF:?set the proof shared by the local services}"
: "${PAYMENT_LINK_RESOLVE_PROXY_PROOF:?set the proof expected by Local BNPL}"
: "${IDENTITY_ACCESS_JWT_ISSUER:=parstis-identity-local}"
: "${IDENTITY_ACCESS_JWT_AUDIENCE:=parstis-services-local}"
for value in "$GATEWAY_TRUST_PROOF" "$PAYMENT_LINK_RESOLVE_PROXY_PROOF"; do
    case "$value" in
      *[!A-Za-z0-9_.-]*|__*) echo 'Gateway Proof must be a safe token, not a template placeholder' >&2; exit 1 ;;
    esac
done
for value in "$IDENTITY_ACCESS_JWT_ISSUER" "$IDENTITY_ACCESS_JWT_AUDIENCE"; do
    case "$value" in
      *[!A-Za-z0-9_.:/-]*|__*) echo 'Invalid Local JWT issuer or audience' >&2; exit 1 ;;
    esac
done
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
sed \
  -e "s|__DPAY_DEV_LOG_BODY_PATH__|$body_log_path|g" \
  -e "s|__DPAY_GATEWAY_TRUST_PROOF__|$GATEWAY_TRUST_PROOF|g" \
  -e "s|__DPAY_JWT_ISSUER__|$IDENTITY_ACCESS_JWT_ISSUER|g" \
  -e "s|__DPAY_JWT_AUDIENCE__|$IDENTITY_ACCESS_JWT_AUDIENCE|g" \
  -e "s|__REQUIRED_PAYMENT_LINK_RESOLVE_PROXY_PROOF__|$PAYMENT_LINK_RESOLVE_PROXY_PROOF|g" \
  /etc/envoy/envoy.template.yaml > /tmp/local-envoy.yaml
exec envoy -c /tmp/local-envoy.yaml --log-level "${ENVOY_LOG_LEVEL:-info}" "$@"
