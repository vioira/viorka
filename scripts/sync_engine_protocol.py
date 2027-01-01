#!/usr/bin/env python3
"""Synchronize the engine contract helpers and pinned catalog, without network IO."""
import argparse
from pathlib import Path
root = Path(__file__).resolve().parents[1]
p = argparse.ArgumentParser()
p.add_argument('--check', action='store_true')
p.add_argument('--agent', type=Path, default=root.parent / 'viorka-agent')
a = p.parse_args()
pairs = [(root / 'api/agent/v1/engine-releases.json', root / 'protocol/v1/engine-releases.json')]
pairs.append((root / 'scripts/generate_protocol.py', a.agent / 'scripts/generate_protocol.py'))
for name in ['agent_update.go', 'user_agent.go', 'certificate.go', 'models.gen.go', 'decode.go', 'engine_endpoints.go', 'engine.go', 'hopping.go', 'singbox_admission.go', 'engine_catalog.go', 'engine_routing.go', 'engine_configuration.go', 'tcp_probe.go', 'telemetry.go', 'service_activity.go', 'traffic.go', 'traffic_test.go', 'daily_traffic.go', 'origin.go', 'reality_probe.go', 'reality-catalog.json']:
    pairs.append((root / 'protocol/v1' / name, a.agent / 'protocol/v1' / name))
pairs += [(root / 'api/agent/v1/engine-releases.json', a.agent / 'protocol/v1/engine-releases.json'), (root / 'api/agent/v1/envelope.schema.json', a.agent / 'protocol/v1/envelope.schema.json')]
pairs.append((root / 'api/agent/v1/panel-origins.json', a.agent / 'internal/config/panel-origins.json'))
for example in (root / 'api/agent/v1/examples').glob('node.metrics*.json'):
    pairs.append((example, a.agent / 'protocol/v1/testdata' / example.name))
# The scanner runs identically at both probe locations. Only its module import differs.
scanner = Path('internal/realityprobe/probe.go')
agent_scanner = a.agent / scanner
scanner_bytes = (root / scanner).read_bytes().replace(b'github.com/vioira/viorka/', b'github.com/vioira/viorka-agent/')
if a.check:
    if not agent_scanner.exists() or agent_scanner.read_bytes() != scanner_bytes:
        raise SystemExit(f'REALITY scanner drift: {agent_scanner}')
else:
    agent_scanner.parent.mkdir(parents=True, exist_ok=True)
    agent_scanner.write_bytes(scanner_bytes)
for source, target in pairs:
    if a.check:
        if not target.exists() or source.read_bytes() != target.read_bytes():
            raise SystemExit(f'engine contract drift: {target}')
    else:
        target.write_bytes(source.read_bytes())
print('Engine contracts synchronized' if not a.check else 'Engine contracts match')
