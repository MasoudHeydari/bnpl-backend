#!/usr/bin/env bash
# Runs the Policy Maker load profile against a disposable PostgreSQL database.
#
#   COLLECTIONS_TEST_DATABASE_URL=postgres://... ./run_load_test.sh [smoke|full]
#
# smoke (default): 50 policies/family, 3s phases at 10k and 30k requests/minute.
# full           : 1000 policies/family, 30s phases at 10k, 30k and unthrottled.
# Every POLICY_LOAD_* variable documented in README.md overrides the preset.
set -euo pipefail

SCRIPT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/run_load_test.sh"
ROOT="$(cd "$(dirname "$SCRIPT")/../../.." && pwd)"
if [[ "${1:-}" != --loaded-test-env ]]; then
	exec python3 -B "$ROOT/scripts/test/lib/env_config.py" "$SCRIPT" bash "$SCRIPT" --loaded-test-env "$@"
fi
shift
cd "$ROOT"

if [[ "${1:-}" == --help || "${1:-}" == -h ]]; then
	echo "usage: $0 [smoke|full] [--env-file PATH]"
	exit 0
fi
if [[ "$#" -gt 1 ]]; then
	echo "usage: $0 [smoke|full] [--env-file PATH]" >&2
	exit 2
fi
if [[ "$#" -eq 1 ]]; then
	mode="$1"
else
	mode=smoke
	[[ "${POLICY_LOAD_FULL:-0}" == 1 ]] && mode=full
fi
case "$mode" in
smoke) export POLICY_LOAD_FULL=0 ;;
full) export POLICY_LOAD_FULL=1 ;;
*)
	echo "usage: $0 [smoke|full] [--env-file PATH]" >&2
	exit 2
	;;
esac

export POLICY_LOAD_OUTPUT="${POLICY_LOAD_OUTPUT:-$ROOT/scripts/test/policy-maker-load/results/${mode}-$(date -u +%Y%m%dT%H%M%SZ).json}"
cmd=(
	go test
	-tags="development integration"
	-count=1 -timeout=60m -v
	-run 'TestPostgreSQLPolicyMaker_LoadProfile$'
	./pkg/core/usecase/policymanagementuc/
)
if [[ -z "${COLLECTIONS_TEST_DATABASE_URL:-}" ]]; then
	# Reuse the repository's isolated PostgreSQL provisioning and cleanup.
	INTEGRATION_POSTGRES_MODE=auto exec bash scripts/test/testing/run-integration-tests.sh "${cmd[@]}"
fi
if [[ "${POLICY_LOAD_CONFIRM_ISOLATED:-0}" != 1 ]]; then
	echo "Set POLICY_LOAD_CONFIRM_ISOLATED=1 only for a disposable PostgreSQL database" >&2
	exit 2
fi
exec "${cmd[@]}"
