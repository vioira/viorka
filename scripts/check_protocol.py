#!/usr/bin/env python3
"""Validate protocol schema, examples and planned message naming."""
from pathlib import Path
import json
import re

root = Path(__file__).resolve().parents[1]
schema = json.loads((root / 'api/agent/v1/envelope.schema.json').read_text())
allowed_type = re.compile(schema['properties']['type']['pattern'])
assert allowed_type.fullmatch('system.hello_ack'), 'message pattern must accept planned names'
assert allowed_type.fullmatch('task.dispatch')
assert not allowed_type.fullmatch('shell.exec; rm -rf /')
examples = list((root / 'api/agent/v1/examples').glob('*.json'))
assert examples, 'no contract examples found'
required = set(schema['required'])
for file in examples:
    data = json.loads(file.read_text())
    assert required <= data.keys(), (file, required - data.keys())
    assert data['version'] == schema['properties']['version']['const'], file
    assert allowed_type.fullmatch(data['type']), file
    assert isinstance(data['payload'], dict), file
from jsonschema import Draft202012Validator
from protocol_formats import FORMATS
Draft202012Validator.check_schema(schema)
validator = Draft202012Validator(schema, format_checker=FORMATS)
payload_types = {'engine.endpoints':'EngineEndpointBackup','node.telemetry.ready':'TelemetryReady','node.telemetry.activated':'TelemetryActivated','node.settings.v3':'TelemetrySettings','node.settings.v3_result':'TelemetrySettingsResult','node.metrics.v3':'TelemetryBatch','node.metrics.receipt':'TelemetryReceipt','node.metrics.demand':'TelemetryDemand','node.metrics.demand_result':'TelemetryDemandResult','node.inventory':'NodeInventory','system.hello':'Hello','system.hello_ack':'HelloAck','node.heartbeat':'Heartbeat','task.dispatch':'TaskDispatch','task.ack':'TaskReply','task.result':'TaskReply'}
for file in examples:
    data=json.loads(file.read_text());validator.validate(data)
    if data['type'] in payload_types:
        sub={'$ref':'#/$defs/'+payload_types[data['type']], '$defs':schema['$defs']}
        Draft202012Validator(sub, format_checker=FORMATS).validate(data['payload'])
service_schema = Draft202012Validator({'$ref': '#/$defs/EngineService', '$defs': schema['$defs']})
for protocol in ('socks5', 'http'):
    plain = dict(protocol=protocol, id='proxy', name='LAN proxy', enabled=True, listen_host='127.0.0.1',
                 listen_port=1080, target_port=0, target_host='', server_name='', private_key='', uuid='',
                 short_ids=[], username='local-client', password='example-password')
    service_schema.validate(plain)
    for field in ('username', 'password'):
        assert not service_schema.is_valid({k: v for k, v in plain.items() if k != field})
    for incompatible in (dict(certificate_source='local', certificate_id='cert_lan'), dict(method='aes-128-gcm'),
                         dict(short_ids=['ff']), dict(target_port=443), dict(username='a:b'),
                         dict(password='x' * 256), dict(password='password\n'),
                         dict(protocol='shadowsocks', method='aes-128-gcm')):
        assert not service_schema.is_valid(dict(plain, **incompatible))

udp = dict(protocol='udp', id='relay', name='QUIC relay', enabled=True, listen_host='127.0.0.1',
           listen_port=8443, target_host='edge.example', target_port=443, server_name='', uuid='',
           private_key='', short_ids=[])
relay = dict(name='realm', version='2.9.6', revision=1, run_intent='running', allow_unreachable=False, services=[udp])
engine_schema = Draft202012Validator({'$ref': '#/$defs/EngineCommand', '$defs': schema['$defs']})
engine_schema.validate(relay)
assert not engine_schema.is_valid(dict(relay, name='xray'))
for invalid in (dict(password='secret'), dict(target_port=0), dict(short_ids=['aa'])):
    assert not engine_schema.is_valid(dict(relay, services=[dict(udp, **invalid)]))

# Certificate material is legal only in a typed sync dispatch. Check the
# operation and result unions here as the model generator only emits structs.
dispatch_schema = Draft202012Validator({'$ref': '#/$defs/TaskDispatch', '$defs': schema['$defs']}, format_checker=FORMATS)
base = dict(task_id='task', resource_kind='certificate', resource_id='cert_edge',
            deadline_at='2026-12-01T00:00:45Z', idempotency_key='cert-edge-v1', attempt=1)
sync = dict(certificate_id='cert_edge', version=1, leaf_sha256='a' * 64,
            fullchain_pem='chain fixture', privkey_pem='key fixture',
            engines=[dict(name='sing-box', engine_id='eng-one', expected_revision=1, run_intent='stopped', service_ids=['service'])])
inspect = dict(certificate_ids=['cert_edge'], probe_handshakes=True)
sync_task = dict(base, operation='certificate.sync', certificate_sync=sync)
inspect_task = dict(base, operation='certificate.inspect', certificate_inspect=inspect)
dispatch_schema.validate(sync_task)
dispatch_schema.validate(inspect_task)
dispatch_schema.validate(dict(sync_task, certificate_sync=dict(sync, engines=[])))
for invalid in (dict(sync_task, operation='node.inspect'), dict(inspect_task, certificate_sync=sync),
                dict(sync_task, attempt=0), dict(sync_task, resource_kind='engine'),
                dict(inspect_task, certificate_inspect=dict(inspect, certificate_ids=[])), dict(sync_task, certificate_sync=dict(sync, privkey_pem='k' * 16385)),
                dict(inspect_task, certificate_inspect=dict(inspect, certificate_ids=['../cert']))):
    assert not dispatch_schema.is_valid(invalid), 'invalid certificate dispatch was accepted'

reply_schema = Draft202012Validator({'$ref': '#/$defs/TaskReply', '$defs': schema['$defs']})
reply = dict(task_id='task', attempt=1, resource_id='cert_edge', state='succeeded',
             certificate_inspect_result=dict(certificates=[]))
reply_schema.validate(reply)
assert not reply_schema.is_valid(dict(reply, state='accepted')), 'ACK accepted certificate observations'
assert not reply_schema.is_valid(dict(reply, certificate_inspect_result=dict(certificates=[], privkey_pem='key'))), 'reply accepted private material'

# Legacy proxy.apply example remains valid schema, but is not an authorized M0 operation.
assert json.loads((root/'api/agent/v1/examples/task.dispatch.json').read_text())['payload']['operation']=='proxy.apply'
print(f'Agent envelope and typed payload schemas: {len(examples)} examples OK')
