#!/usr/bin/env bash

set -Eeuo pipefail

die() {
	printf 'integration test setup: %s\n' "$*" >&2
	exit 1
}

require_external_environment() {
	local name
	for name in \
		COLLECTIONS_TEST_DATABASE_URL \
		DATABASE_SECURITY_TEST_URL \
		COLLECTIONS_RUNTIME_TEST_URL \
		POSTGRES_HOST \
		POSTGRES_PORT \
		POSTGRES_DB \
		POSTGRES_USER \
		POSTGRES_PASSWORD; do
		if [[ -z "${!name:-}" ]]; then
			die "${name} is required when INTEGRATION_POSTGRES_MODE=external"
		fi
	done
}

script="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)/run-integration-tests.sh"
root="$(cd -- "$(dirname -- "$script")/../../.." && pwd)"
if [[ "${1:-}" == -- && "${2:-}" == --suite-env-loaded ]]; then
	shift 2
else
	if [[ "${1:-}" == -h || "${1:-}" == --help ]]; then
		printf '%s\n' 'Usage: run-integration-tests.sh [--env-file PATH] [--] TEST_COMMAND [ARGS...]'
		exit 0
	fi

	env_args=()
	case "${1:-}" in
	--env-file)
		[[ "$#" -ge 2 && -n "$2" && "$2" != --* ]] || die "--env-file requires a path"
		env_args=("$1" "$2")
		shift 2
		;;
	--env-file=*)
		env_args=("$1")
		shift
		;;
	esac
	[[ "${1:-}" != --env-file && "${1:-}" != --env-file=* ]] || die "--env-file may appear only once"
	[[ "${1:-}" != -- ]] || shift
	exec python3 -B "$root/scripts/test/lib/env_config.py" "$script" bash "$script" "${env_args[@]}" -- --suite-env-loaded "$@"
fi

[[ "$#" -gt 0 ]] || die "test command is required"
cd "$root"

mode="${INTEGRATION_POSTGRES_MODE:-auto}"
case "$mode" in
external)
	require_external_environment
	[[ "${INTEGRATION_CONFIRM_DISPOSABLE:-}" == 1 ]] || die "set INTEGRATION_CONFIRM_DISPOSABLE=1 only for a disposable database"
	python3 -B "$(dirname -- "$script")/check_external_db.py" || exit 1
	printf '%s\n' 'Using the explicitly configured disposable PostgreSQL test cluster.'
	exec "$@"
	;;
auto) ;;
*) die "unsupported INTEGRATION_POSTGRES_MODE: ${mode} (expected auto or external)" ;;
esac

engine="${INTEGRATION_CONTAINER_ENGINE:-docker}"
case "$engine" in
docker | podman) ;;
*) die "unsupported container engine: ${engine} (expected docker or podman)" ;;
esac
command -v "$engine" >/dev/null 2>&1 || die "${engine} is not installed"

image="${INTEGRATION_POSTGRES_IMAGE:-docker.arvancloud.ir/postgres:18.7-alpine}"
container="bnpl-integration-${UID:-0}-$$"
database="bnpl_integration"
admin_user="admin"
admin_password="bnpl-integration-admin"
runtime_user="bnpl"
runtime_password="security-test-runtime"
started=false
owned_volumes=()
schema_in_container="/tmp/bnpl-integration-000_schema.sql"

cleanup() {
	[[ "$started" == true ]] || return 0
	local failed=0 volume
	# This runner creates no shared or named mounts: all volume mounts on
	# its disposable container were allocated for this run by the image.
	if "$engine" container inspect "$container" >/dev/null 2>&1; then
		"$engine" rm --force --volumes "$container" >/dev/null 2>&1 || true
	fi
	for volume in "${owned_volumes[@]}"; do
		# Auto-removal may race explicit removal. Remove only volumes whose
		# names were captured from this exact container, never prune.
		if "$engine" volume inspect "$volume" >/dev/null 2>&1; then
			"$engine" volume rm "$volume" >/dev/null || failed=1
		fi
		if "$engine" volume inspect "$volume" >/dev/null 2>&1; then
			printf 'integration cleanup: volume %s remains
' "$volume" >&2
			failed=1
		fi
	done
	if "$engine" container inspect "$container" >/dev/null 2>&1; then
		printf 'integration cleanup: container %s remains
' "$container" >&2
		failed=1
	fi
	if ! "$engine" info >/dev/null 2>&1; then
		printf 'integration cleanup: cannot verify resource removal
' >&2
		failed=1
	fi
	if [[ "$failed" == 0 ]]; then
		printf 'Cleaned isolated PostgreSQL container %s and %d recorded volumes.
' "$container" "${#owned_volumes[@]}"
	fi
	return "$failed"
}

on_exit() {
	local status=$?
	trap - EXIT INT TERM
	if ! cleanup; then
		[[ "$status" != 0 ]] || status=1
	fi
	exit "$status"
}

trap on_exit EXIT
trap 'exit 130' INT TERM

printf 'Starting isolated PostgreSQL container %s from %s.\n' "$container" "$image"

# Fail fast if the daemon is unreachable instead of hanging on run/pull.
if ! "$engine" info >/dev/null 2>&1; then
	die "${engine} daemon is not reachable (check ${engine} info / socket permissions)"
fi

# Ensure the image is present with visible progress. Silent docker run hides
# registry pulls and looks like a hang when Hub/mirror is slow.
if ! "$engine" image inspect "$image" >/dev/null 2>&1; then
	printf 'Pulling PostgreSQL image %s (this can take a while)...\n' "$image"
	"$engine" pull "$image"
fi

printf 'Creating container...\n'
"$engine" run --detach --rm \
	--name "$container" \
	--publish '127.0.0.1::5432' \
	--env "POSTGRES_DB=${database}" \
	--env "POSTGRES_USER=${admin_user}" \
	--env "POSTGRES_PASSWORD=${admin_password}" \
	"$image" >/dev/null
started=true
# Record anonymous volume names while the exact disposable container exists.
# Inspection failure is a setup failure; the EXIT trap still removes it.
volume_names="$("$engine" container inspect --format '{{range .Mounts}}{{if eq .Type "volume"}}{{println .Name}}{{end}}{{end}}' "$container")" || die "cannot identify disposable container volumes"
while IFS= read -r volume; do
	[[ -z "$volume" ]] || owned_volumes+=("$volume")
done <<<"$volume_names"

port=""
printf 'Waiting for published port...\n'
for _ in {1..30}; do
	port_output=$("$engine" port "$container" '5432/tcp' 2>/dev/null || true)
	port=$(sed -n 's/.*:\([0-9][0-9]*\)$/\1/p' <<<"$port_output" | head -n 1)
	[[ -n "$port" ]] && break
	sleep 1
done
[[ -n "$port" ]] || die "could not determine the isolated PostgreSQL port"

ready=false
printf 'Waiting for PostgreSQL readiness on loopback port %s...\n' "$port"
for _ in {1..60}; do
	if "$engine" exec "$container" pg_isready --quiet --username "$admin_user" --dbname "$database"; then
		ready=true
		break
	fi
	sleep 1
done
[[ "$ready" == true ]] || die "isolated PostgreSQL did not become ready"

# Official postgres images briefly mark the temporary init server ready, then
# shut it down before starting the durable postmaster. Without this pause the
# first psql can fail with "FATAL: the database system is shutting down".
sleep 2

baseline="pkg/adapter/db/postgres/migrationsrp/000_schema.sql"
[[ -f "$baseline" ]] || die "baseline schema not found: ${baseline}"

# Mirror production's separation of administrative, schema-owner, migrator,
# and restricted Runtime roles. The migrator must explicitly assume owner.
printf 'Creating roles and bnpl schema...\n'
"$engine" exec "$container" psql \
	--set ON_ERROR_STOP=1 \
	--username "$admin_user" \
	--dbname "$database" \
	--command "CREATE ROLE bnpl_owner NOLOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS; CREATE ROLE bnpl_migrator LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD 'security-test-migrator'; GRANT bnpl_owner TO bnpl_migrator WITH INHERIT FALSE, SET TRUE; CREATE ROLE ${runtime_user} LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD '${runtime_password}'; CREATE SCHEMA bnpl AUTHORIZATION bnpl_owner;" \
	>/dev/null

# Copy the baseline into the container and apply with -f. Piping a multi-MB
# schema through `docker exec -i ... --file -` has hung on some Docker Engine
# versions (attach/stdin stall with no progress).
printf 'Applying baseline schema %s...\n' "$baseline"
"$engine" cp "$baseline" "${container}:${schema_in_container}"
"$engine" exec "$container" psql \
	--set ON_ERROR_STOP=1 \
	--username "bnpl_migrator" \
	--dbname "$database" \
	--command "SET ROLE bnpl_owner" \
	--file "$schema_in_container" \
	>/dev/null
"$engine" exec "$container" rm -f "$schema_in_container" >/dev/null

"$engine" exec "$container" psql \
	--set ON_ERROR_STOP=1 \
	--username "$admin_user" \
	--dbname "$database" \
	--command "ALTER ROLE ${admin_user} IN DATABASE ${database} SET search_path = bnpl, pg_catalog;" \
	>/dev/null

admin_url="postgres://${admin_user}:${admin_password}@127.0.0.1:${port}/${database}?sslmode=disable"
runtime_url="postgres://${runtime_user}:${runtime_password}@127.0.0.1:${port}/${database}?sslmode=disable"

printf 'PostgreSQL is ready on loopback port %s; running integration tests.\n' "$port"
env \
	COLLECTIONS_TEST_DATABASE_URL="$admin_url" \
	DATABASE_SECURITY_TEST_URL="$admin_url" \
	COLLECTIONS_RUNTIME_TEST_URL="$runtime_url" \
	POSTGRES_HOST='127.0.0.1' \
	POSTGRES_PORT="$port" \
	POSTGRES_DB="$database" \
	POSTGRES_USER="$admin_user" \
	POSTGRES_PASSWORD="$admin_password" \
	POSTGRES_SSL_MODE='disable' \
	"$@"
