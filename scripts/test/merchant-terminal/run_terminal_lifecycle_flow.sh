#!/usr/bin/env bash
set +x  # Never expand a supplied bearer token in shell traces.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
cd "$ROOT"

exec python3 -B "$ROOT/scripts/test/merchant-terminal/terminal_lifecycle_flow.py" "$@"
