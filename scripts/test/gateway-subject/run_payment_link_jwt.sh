#!/usr/bin/env bash
set -euo pipefail

root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../../.." && pwd)"
exec python3 -B "$root/scripts/test/gateway-subject/payment_link_jwt.py" "$@"
