#!/usr/bin/env bash
# Static checks always; Docker runtime validation only when available.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/../../../../.." && pwd)"
cd "$ROOT"
LOCAL="$ROOT/deploy/infrastructure/local"
python3 - <<'PYYAML'
from pathlib import Path
import yaml
root = Path('deploy/infrastructure/local')
for path in [Path('docker-compose.local.yml'), *root.glob('*/compose.yaml'),
             Path('deploy/gateway/local/envoy/compose.yaml'), root/'loki/config.yaml',
             root/'tempo/config.yaml', * (root/'grafana/provisioning').rglob('*.yml')]:
    yaml.safe_load(path.read_text())
    print('OK yaml', path)
PYYAML
python3 "$LOCAL/loki/scripts/check-selection.py"
if command -v docker >/dev/null 2>&1; then
  make -C deploy local-config
  alloy_image=$(make -s -C "$LOCAL/alloy" print-image)
  tempo_image=$(make -s -C "$LOCAL/tempo" print-image)
  loki_image=$(make -s -C "$LOCAL/loki" print-image)
  if docker image inspect "$alloy_image" >/dev/null 2>&1; then
    docker run --rm --env-file "$LOCAL/alloy/.env" "$alloy_image" validate /etc/alloy/config.alloy
  else echo 'NOTE: build Alloy first for image validation'; fi
  if docker image inspect "$tempo_image" >/dev/null 2>&1; then
    docker run --rm --env-file "$LOCAL/tempo/.env" "$tempo_image" -config.expand-env=true -config.verify
  else echo 'NOTE: build Tempo first for image validation'; fi
  if docker image inspect "$loki_image" >/dev/null 2>&1; then
    docker run --rm --env-file "$LOCAL/loki/.env" "$loki_image" -verify-config=true
  else echo 'NOTE: build Loki first for image validation'; fi
else
  echo 'NOTE: Docker unavailable; runtime validation skipped'
fi
