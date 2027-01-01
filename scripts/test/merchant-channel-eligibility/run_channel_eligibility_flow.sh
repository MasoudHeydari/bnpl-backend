#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../../.." && pwd)"
exec python3 "$ROOT/scripts/test/merchant-channel-eligibility/channel_eligibility_flow.py" "$@"
