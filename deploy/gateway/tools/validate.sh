#!/usr/bin/env bash
# Validate a Hamravesh template without reading deployment credentials or contacting upstreams.
set -euo pipefail

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
chmod 755 "$tmp"
image=docker.arvancloud.ir/envoyproxy/envoy:v1.40.2

grep -Fq '__DPAY_GATEWAY_TRUST_PROOF__' "$1"
grep -Fq '__DPAY_JWT_ISSUER__' "$1"
grep -Fq '__DPAY_JWT_AUDIENCE__' "$1"
sed \
  -e 's|__DPAY_GATEWAY_TRUST_PROOF__|fixture-validation-proof|g' \
  -e 's|__DPAY_JWT_ISSUER__|https://fixture.invalid/issuer|g' \
  -e 's|__DPAY_JWT_AUDIENCE__|fixture-validation-audience|g' \
  -e 's|__REQUIRED_PAYMENT_LINK_RESOLVE_PROXY_PROOF__|fixture-link-proof|g' \
  -e 's|__REQUIRED_MERCHANT_SIGNUP_PROXY_PROOF__|fixture-signup-proof|g' \
  "$1" > "$tmp/envoy.yaml"
mkdir "$tmp/certs"
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj /CN=fixture.invalid \
  -keyout "$tmp/certs/tls.key" -out "$tmp/certs/tls.crt" >/dev/null 2>&1
chmod 644 "$tmp/certs/tls.key" "$tmp/certs/tls.crt"
cp "$tmp/certs/tls.crt" "$tmp/certs/api.bnpl.test.pem"
cp "$tmp/certs/tls.key" "$tmp/certs/api.bnpl.test-key.pem"
docker run --rm --pull never --network none --entrypoint envoy \
  -v "$tmp/envoy.yaml:/fixture.yaml:ro" \
  -v "$tmp/certs:/etc/envoy/certs:ro" \
  "$image" --mode validate -c /fixture.yaml
