#!/bin/sh
# Render only vetted scalar substitutions. Never print effective config.
set -eu
: "${GATEWAY_TRUST_PROOF:?set the proof shared by the local services}"
: "${PAYMENT_LINK_RESOLVE_PROXY_PROOF:?set the proof expected by Local BNPL}"
: "${IDENTITY_ACCESS_JWT_ISSUER:=parstis-identity-local}"
: "${IDENTITY_ACCESS_JWT_AUDIENCE:=parstis-services-local}"
# Merchant onboarding can share the Identity team's local proof without
# changing the proof used by other upstreams.
signup_proof="${IDENTITY_TRUSTED_GATEWAY_PROOF:-$GATEWAY_TRUST_PROOF}"
for value in "$GATEWAY_TRUST_PROOF" "$PAYMENT_LINK_RESOLVE_PROXY_PROOF"; do
    case "$value" in
      *[!A-Za-z0-9_.-]*|__*) echo 'Gateway Proof must be a safe token, not a template placeholder' >&2; exit 1 ;;
    esac
done
case "$signup_proof" in
    *[!A-Za-z0-9_.+/=-]*|__*) echo 'Invalid Local Merchant signup proof' >&2; exit 1 ;;
esac
for value in "$IDENTITY_ACCESS_JWT_ISSUER" "$IDENTITY_ACCESS_JWT_AUDIENCE"; do
    case "$value" in
      *[!A-Za-z0-9_.:/-]*|__*) echo 'Invalid Local JWT issuer or audience' >&2; exit 1 ;;
    esac
done
log_bodies="${ENVOY_DEV_LOG_BODIES:-false}"
case "$log_bodies" in
  true|false) ;;
  *) echo 'ENVOY_DEV_LOG_BODIES must be true or false' >&2; exit 1 ;;
esac
umask 077
sed \
  -e "s|__DPAY_DEV_LOG_BODIES__|$log_bodies|g" \
  -e "s|__DPAY_GATEWAY_TRUST_PROOF__|$GATEWAY_TRUST_PROOF|g" \
  -e "s|__REQUIRED_MERCHANT_SIGNUP_PROXY_PROOF__|$signup_proof|g" \
  -e "s|__DPAY_JWT_ISSUER__|$IDENTITY_ACCESS_JWT_ISSUER|g" \
  -e "s|__DPAY_JWT_AUDIENCE__|$IDENTITY_ACCESS_JWT_AUDIENCE|g" \
  -e "s|__REQUIRED_PAYMENT_LINK_RESOLVE_PROXY_PROOF__|$PAYMENT_LINK_RESOLVE_PROXY_PROOF|g" \
  /etc/envoy/envoy.template.yaml > /tmp/local-envoy.yaml
exec envoy -c /tmp/local-envoy.yaml --log-level "${ENVOY_LOG_LEVEL:-info}" "$@"
