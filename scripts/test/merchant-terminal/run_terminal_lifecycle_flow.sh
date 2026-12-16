#!/usr/bin/env bash
set +x  # Never trace supplied local configuration or credentials in shell traces.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"

exec python3 -B "$ROOT/scripts/test/merchant-terminal/terminal_lifecycle_flow.py" "$@"
