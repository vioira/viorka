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
payload_types = {'engine.service_meter':'TelemetryServiceMeterRequest','engine.service_meter_result':'TelemetryServiceMeterResult','engine.endpoints':'EngineEndpointBackup','node.telemetry.ready':'TelemetryReady','node.telemetry.activated':'TelemetryActivated','node.settings.v3':'TelemetrySettings','node.settings.v3_result':'TelemetrySettingsResult','node.metrics.v3':'TelemetryBatch','node.metrics.receipt':'TelemetryReceipt','node.metrics.demand':'TelemetryDemand','node.metrics.demand_result':'TelemetryDemandResult','node.inventory':'NodeInventory','system.hello':'Hello','system.hello_ack':'HelloAck','node.heartbeat':'Heartbeat','task.dispatch':'TaskDispatch','task.ack':'TaskReply','task.result':'TaskReply'}
for file in examples:
    data=json.loads(file.read_text());validator.validate(data)
    if data['type'] == 'node.metrics.v3':
        assert data['message_id'] == data['payload']['batch_id'], file
    if data['type'] == 'node.metrics.receipt':
        assert data['message_id'] != data['correlation_id'] == data['payload']['batch_id'], file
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

for proto in ('hysteria2', 'tuic'):
    quic = dict(protocol=proto, id='quic', name='QUIC', enabled=True, listen_host='127.0.0.1',
                listen_port=443, target_port=0, target_host='', server_name='edge.example', private_key='',
                uuid='12345678-1234-4234-8234-123456789012' if proto == 'tuic' else '',
                short_ids=[], password='fixture', certificate_id='cert_edge', certificate_source='panel',
                certificate_version=1, certificate_sha256='a' * 64)
    service_schema.validate(quic)
    obfs = dict(obfs='salamander', obfs_password='a' * 64)
    page = dict(masquerade='static', masquerade_title='Welcome', masquerade_body='Hello')
    for options in (obfs, page, {**obfs, **page}, dict(masquerade='proxy', masquerade_url='https://site.example.com')):
        assert service_schema.is_valid(dict(quic, **options)) == (proto == 'hysteria2')
    for options in (dict(obfs='salamander'), dict(obfs_password='a' * 64), dict(obfs, obfs='unknown'),
                    dict(obfs, obfs_password='short'), dict(masquerade='proxy'), dict(masquerade_url='https://site.example.com'),
                    dict(masquerade_title='unused'), dict(page, masquerade_body='a'*401)):
        assert not service_schema.is_valid(dict(quic, **options))
    assert service_schema.is_valid(dict(quic, hopping_ports='20000-30000,40000')) == (proto == 'hysteria2')
    for ports in ('', '0', '100:', '100,,101', '1-10;drop', '1-2,' * 16 + '3'):
        assert not service_schema.is_valid(dict(quic, hopping_ports=ports))
    for field in ('certificate_id', 'certificate_source', 'certificate_version', 'certificate_sha256'):
        assert not service_schema.is_valid({k: v for k, v in quic.items() if k != field})
    assert not service_schema.is_valid(dict(quic, certificate_source='local'))
    assert not service_schema.is_valid(dict(quic, certificate_id='edge'))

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

# Shared access tasks and recovery pages must keep credentials confined to ensure.
user = dict(service_id='svc', grant_id='grant', version=4)
engine = dict(name='xray', version='26.10.31', revision=3, run_intent='running',
              allow_unreachable=False, services=[])
user_task = dict(base, operation='engine.user.change', resource_kind='engine', resource_id='engine', config_sha256='a' * 64,
                 engine=dict(engine, user_change=dict(user, action='revoke')))
list_task = dict(user_task, operation='engine.user.list', engine=dict(engine, user_list={}))
dispatch_schema.validate(user_task)
dispatch_schema.validate(list_task)
for invalid in (dict(user_task, operation='engine.apply'),
                dict(user_task, engine=dict(engine, user_change=dict(user, action='ensure'))),
                dict(user_task, engine=dict(engine, user_change=dict(user, action='inspect', uuid='00000000-0000-4000-8000-000000000000'))),
                dict(list_task, engine=dict(engine, user_list=dict(after='grant')))):
    assert not dispatch_schema.is_valid(invalid), 'invalid shared user command was accepted'
page_schema = Draft202012Validator({'$ref': '#/$defs/EngineUserPage', '$defs': schema['$defs']})
page = dict(generation='a' * 32, grants=[dict(user, present=True)])
page_schema.validate(page)
assert not page_schema.is_valid(dict(page, grants=[dict(user, present=True, uuid='sensitive')]))
assert not page_schema.is_valid(dict(page, grants=page['grants'] * 65))
assert not engine_schema.is_valid(dict(engine, relay_admission_only=True))

# sing-box batches fence a published revision and separate intent from credential versions.
singbox = dict(engine, name='sing-box', version='1.14.5')
for proxy in (singbox, engine):
    for mode in ('ipv4_only', 'dual_stack'):
        apply = dict(user_task, operation='engine.apply', engine=dict(proxy, outbound_ip_mode=mode))
        dispatch_schema.validate(apply)
        assert not dispatch_schema.is_valid(dict(apply, operation='engine.inspect'))
        assert not engine_schema.is_valid(dict(relay, outbound_ip_mode=mode))
    assert not engine_schema.is_valid(dict(proxy, outbound_ip_mode='prefer_ipv4'))
change = dict(user, credential_version=2, action='ensure', username='alice', password='fixture')
batch = dict(batch_id='a' * 32, action='sync', changes=[change])
singbox_task = dict(user_task, operation='engine.singbox.users', engine=dict(singbox, singbox_users=batch))
dispatch_schema.validate(singbox_task)
dispatch_schema.validate(dict(singbox_task, engine=dict(singbox, singbox_users=dict(batch_id='a' * 32, action='inspect'))))
for invalid in (
    dict(singbox_task, operation='engine.apply'),
    dict(singbox_task, engine=dict(singbox, revision=0, singbox_users=batch)),
    dict(singbox_task, engine=dict(singbox, version='latest', singbox_users=batch)),
    dict(singbox_task, engine=dict(singbox, version='1.14.4', singbox_users=batch)),
    dict(singbox_task, engine=dict(singbox, singbox_users=dict(batch, action='inspect'))),
    dict(singbox_task, engine=dict(singbox, singbox_users=dict(batch, changes=[dict(change, action='revoke')]))),
    dict(singbox_task, engine=dict(singbox, singbox_users=dict(batch, changes=[change]*97))),
):
    assert not dispatch_schema.is_valid(invalid), 'invalid sing-box batch was accepted'
policy = dict(sequence=1, blocks=[dict(service_id="service", assignment='a'*32, reason='exhausted'),
                                 dict(grant_id='grant', version=2, credential_version=1, reason='expired')])
live = dict(user_task, operation='engine.singbox.admission', engine=dict(singbox, singbox_admission=policy))
dispatch_schema.validate(live)
dispatch_schema.validate(dict(live, engine=dict(singbox, singbox_admission=dict(policy, inspect=True, blocks=[]))))
for invalid in (dict(live, operation='engine.apply'), dict(live, engine=singbox),
                dict(live, engine=dict(engine, singbox_admission=policy)),
                dict(live, engine=dict(singbox, singbox_admission=dict(sequence=1))),
                dict(live, engine=dict(singbox, singbox_admission=dict(policy, blocks=[dict(policy['blocks'][0], port=80)])))):
    assert not dispatch_schema.is_valid(invalid), 'invalid live quota command accepted'
for blocks in ([dict(policy['blocks'][0], reason='grant_meter_stale')],
               [dict(policy['blocks'][1], reason='listener_meter_waiting')],
               [dict(policy['blocks'][0], service_id=f's{i}') for i in range(33)],
               [dict(policy['blocks'][1], grant_id=f'g{i}') for i in range(257)]):
    assert not dispatch_schema.is_valid(dict(live, engine=dict(singbox, singbox_admission=dict(policy, blocks=blocks))))
boundary = dict(grant_id='alice', epoch='a'*32, up=123, down=345)
receipt = dict(sequence=8, policy_sha256='b'*64, state='applied', sampled_at='2026-12-18T06:30:00Z', meters=[boundary])
observed = dict(name='sing-box', version='1.14.5', revision=3, status='running', error_code='', singbox_admission=receipt)
result = dict(task_id='quota', resource_id='engine', state='succeeded', attempt=1, engine=observed)
reply_schema.validate(result)
reply_schema.validate(dict(result, engine=dict(observed, singbox_admission=dict(receipt, state='drift', observed_sequence=9, meters=[]))))
for invalid in (dict(observed, status='installed'), dict(observed, name='xray'),
                dict(observed, singbox_admission=dict(receipt, observed_sequence=9)),
                dict(observed, singbox_admission=dict(receipt, state='meter_pending')),
                dict(observed, singbox_admission=dict(receipt, meters=[dict(boundary, service_id='svc')]))):
    assert not reply_schema.is_valid(dict(result, engine=invalid)), 'invalid quota receipt accepted'
# Install and upgrade commands require a digest. All commands use the same version range.
install = dict(user_task, operation='engine.install', engine=singbox)
assert not dispatch_schema.is_valid(install)
for name, version in [('sing-box', '1.14.5'), ('sing-box', '1.15.0'), ('realm', '2.10.0'), ('xray', '26.11.1')]:
    dispatch_schema.validate(dict(install, engine=dict(singbox, name=name, version=version, release_sha256='a' * 64)))
for name, version in [('sing-box', '1.14.4'), ('sing-box', '2.0.0'), ('realm', '2.9.5'), ('xray', '26.10.30')]:
    assert not dispatch_schema.is_valid(dict(install, engine=dict(singbox, name=name, version=version, release_sha256='a' * 64)))
plain_service = dict(udp, protocol='socks5', target_host='', target_port=0, shared_users=True)
engine_schema.validate(dict(singbox, singbox_metering=True, services=[plain_service]))
assert not engine_schema.is_valid(dict(singbox, services=[plain_service]))
assert not engine_schema.is_valid(dict(singbox, singbox_metering=True, services=[dict(plain_service, password='fixture')]))

# Legacy proxy.apply example remains valid schema, but is not an authorized M0 operation.
assert json.loads((root/'api/agent/v1/examples/task.dispatch.json').read_text())['payload']['operation']=='proxy.apply'
print(f'Agent envelope and typed payload schemas: {len(examples)} examples OK')
