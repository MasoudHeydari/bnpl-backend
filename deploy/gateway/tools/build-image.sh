#!/usr/bin/env bash
# Build from deployment settings without overwriting tracked Envoy templates.
set -euo pipefail

root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../../.." && pwd)"
environment="$1"
env_file="$2"
shift 2
tmp="$(mktemp "$PWD/.envoy-image.XXXXXX")"
trap 'rm -f -- "$tmp"' EXIT

(cd "$root" && go run ./deploy/gateway/tools/render -env "$environment" -env-file "$env_file" -out "$tmp")
docker build --build-arg "ENVOY_CONFIG_SOURCE=${tmp##*/}" "$@" -f Dockerfile .
