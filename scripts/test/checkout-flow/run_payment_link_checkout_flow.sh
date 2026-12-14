#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
cd "$ROOT"
exec python3 "$ROOT/scripts/test/checkout-flow/payment_link_checkout_flow.py" "$@"
