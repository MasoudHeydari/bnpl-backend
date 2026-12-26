#!/usr/bin/env bash
set +x
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
exec python3 -B "$ROOT/scripts/test/merchant-sales/merchant_sales_flow.py" "$@"
