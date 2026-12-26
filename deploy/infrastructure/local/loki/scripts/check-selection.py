#!/usr/bin/env python3
"""Static regression checks for the local Alloy config (not a runtime test)."""
import re
from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parents[5]
config = (ROOT / 'deploy/infrastructure/local/alloy/config.alloy').read_text()
compose = yaml.safe_load((ROOT / 'deploy/infrastructure/local/alloy/compose.yaml').read_text())
services = ('identity', 'merchant', 'location', 'bnpl', 'document',
            'financial-core', 'customer', 'notification')

host = config.split('discovery.relabel "host" {', 1)[1].split('loki.source.file', 1)[0]
docker = config.split('discovery.relabel "docker" {', 1)[1].split('loki.source.docker', 1)[0]
assert 'values = ["logging.parstis.enabled=true"]' in config
assert re.search(r'regex\s*=\s*"host"\s*action\s*=\s*"keep"', host)
assert re.search(r'regex\s*=\s*"docker"\s*action\s*=\s*"keep"', docker)
assert 'discovery.relabel.host.output' in config
assert 'discovery.relabel.docker.output' in config
allow = re.search(r'regex\s*=\s*"(\(identity-service[^"\n]+\))"', docker)[1]
assert not re.fullmatch(allow, 'unrelated-service')
assert set(allow.strip('()').split('|')) == {s + '-service' for s in services}
for name in services:
    service = name + '-service'
    key = name.upper().replace('-', '_') + '_LOG_SOURCE'
    selector = f'coalesce(sys.env("{key}"), "host")'
    assert host.count(selector) == 2
    assert docker.count(selector) == 1
    for ext in ('log', 'json'):
        assert f'/host-logs/{service}/**/*.{ext}' in host
    assert re.search(r'regex\s*=\s*"' + service + r'"\s*target_label\s*=\s*"source_selection"\s*replacement\s*=\s*' + re.escape(selector), docker)
    assert compose['services']['alloy']['environment'][key] == '${' + key + ':-host}'
    assert any(f':/host-logs/{service}:ro' in mount for mount in compose['services']['alloy']['volumes'])
assert host.count('source_selection  =') == 16
assert config.count('forward_to = [loki.process.services.receiver]') + config.count('forward_to    = [loki.process.services.receiver]') == 2
assert config.count('loki.process "services"') == 1
print('PASS static checks: eight service selectors, host/docker gates, allowlist, opt-in filter, shared pipeline and Compose wiring')
