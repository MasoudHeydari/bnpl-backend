#!/usr/bin/env bash
# Runs the Policy Maker load profile against a disposable PostgreSQL database.
#
#   COLLECTIONS_TEST_DATABASE_URL=postgres://... ./run_load_test.sh [smoke|full]
#
# smoke (default): 50 policies/family, 3s phases at 10k and 30k requests/minute.
# full           : 1000 policies/family, 30s phases at 10k, 30k and unthrottled.
# Every POLICY_LOAD_* variable documented in README.md overrides the preset.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
cd "$ROOT"

if [[ -z "${COLLECTIONS_TEST_DATABASE_URL:-}" ]]; then
	echo "COLLECTIONS_TEST_DATABASE_URL must point at a disposable PostgreSQL database" >&2
	exit 2
fi

mode="${1:-smoke}"
case "$mode" in
smoke) ;;
full) export POLICY_LOAD_FULL=1 ;;
*)
	echo "usage: $0 [smoke|full]" >&2
	exit 2
	;;
esac

export POLICY_LOAD_OUTPUT="${POLICY_LOAD_OUTPUT:-$ROOT/scripts/test/policy-maker-load/results/${mode}-$(date -u +%Y%m%dT%H%M%SZ).json}"

exec go test \
	-tags="development integration" \
	-count=1 -timeout=60m -v \
	-run 'TestPostgreSQLPolicyMaker_LoadProfile$' \
	./pkg/core/usecase/policymanagementuc/
