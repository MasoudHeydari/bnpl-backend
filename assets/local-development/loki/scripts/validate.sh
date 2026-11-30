#!/usr/bin/env bash
# Validate local YAML / Compose interpolation / Alloy syntax.
# Does not start the full stack. Does not touch Kafka/DB/app secrets.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/../../../.." && pwd)"
cd "$ROOT"
ASSETS="$ROOT/assets/local-development"

python3 - <<'PY'
import yaml
from pathlib import Path
for rel in [
    'docker-compose.local.yml',
    'assets/local-development/loki/local-config.yaml',
    'assets/local-development/tempo/config.yaml',
    'assets/local-development/grafana/provisioning/datasources/loki.yml',
    'assets/local-development/grafana/provisioning/datasources/tempo.yml',
]:
    yaml.safe_load(Path(rel).read_text())
    print(f'OK yaml {rel}')
PY

python3 "$ASSETS/loki/scripts/check-selection.py"

if command -v docker >/dev/null 2>&1 && [[ -f .env && -f "$ASSETS/secrets/bnpl_loki_grafana_password" ]]; then
  docker compose -f docker-compose.local.yml --env-file .env config --quiet
  echo "OK docker compose config"
else
  echo "NOTE: Docker, .env or Grafana secret missing — skip compose config"
fi

if [[ -x "${ALLOY_BIN:-}" ]]; then
  "$ALLOY_BIN" validate "$ASSETS/alloy/config.alloy"
  echo "OK alloy validate via ALLOY_BIN"
elif command -v docker >/dev/null 2>&1 && docker image inspect docker.arvancloud.ir/grafana/alloy:v1.22.0 >/dev/null 2>&1; then
  docker run --rm --entrypoint /bin/alloy \
    -v "$ASSETS/alloy/config.alloy:/etc/alloy/config.alloy:ro" \
    docker.arvancloud.ir/grafana/alloy:v1.22.0 validate /etc/alloy/config.alloy
  echo "OK alloy validate via Docker image"
else
  echo "NOTE: no Alloy binary/image — skip runtime config validation"
fi

if [[ -x "${TEMPO_BIN:-}" ]]; then
  TEMPO_BLOCK_RETENTION="${TEMPO_BLOCK_RETENTION:-168h}" \
    "$TEMPO_BIN" -config.file="$ASSETS/tempo/config.yaml" -config.expand-env=true -config.verify
  echo "OK tempo config via TEMPO_BIN"
elif command -v docker >/dev/null 2>&1 && docker image inspect dpay-tempo-local:2.10.0 >/dev/null 2>&1; then
  docker run --rm -e TEMPO_BLOCK_RETENTION="${TEMPO_BLOCK_RETENTION:-168h}" \
    -v "$ASSETS/tempo/config.yaml:/etc/tempo/config.yaml:ro" \
    dpay-tempo-local:2.10.0 -config.expand-env=true -config.verify
  echo "OK tempo config via Docker image"
else
  echo "NOTE: no Tempo binary/image — skip runtime config validation"
fi

echo "validate.sh finished"
