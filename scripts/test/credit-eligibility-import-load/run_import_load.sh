#!/usr/bin/env bash
# Credit eligibility import HTTP load (batch ≤ 1000).
# Requires an explicitly confirmed isolated direct BNPL and admin test context. See README.md.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
exec python3 -B "$ROOT/scripts/test/credit-eligibility-import-load/import_load.py" "$@"
