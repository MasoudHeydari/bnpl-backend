#!/usr/bin/env bash
# Credit eligibility import HTTP load (batch ≤ 1000).
# Requires an explicitly confirmed loopback gateway and admin JWT. See README.md.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
cd "$ROOT"

exec python3 scripts/test/credit-eligibility-import-load/import_load.py "$@"
