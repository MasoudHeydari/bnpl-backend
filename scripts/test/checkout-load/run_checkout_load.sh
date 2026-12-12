#!/usr/bin/env bash
# Checkout Hosted GET / optional confirm-status / opt-in confirm load.
# See README.md — requires live BNPL + checkout token.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
cd "$ROOT"

exec python3 scripts/test/checkout-load/checkout_load.py "$@"
