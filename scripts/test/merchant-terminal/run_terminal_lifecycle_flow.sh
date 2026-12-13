#!/usr/bin/env bash
set +x  # Never expand a supplied bearer token in shell traces.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
cd "$ROOT"

: "${BNPL_API_BASE:?set the HTTPS origin of the verified isolated local gateway}"
: "${BNPL_MERCHANT_JWT:?set an authorized workspace JWT without the Bearer prefix}"
: "${BNPL_EXTERNAL_OUTLET_ID:?set an external outlet UUID within that workspace}"
: "${BNPL_TERMINAL_CHANNEL:?set online or pos; there is no default}"

exec python3 -B "$ROOT/scripts/test/merchant-terminal/terminal_lifecycle_flow.py"
