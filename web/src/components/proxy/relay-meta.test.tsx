import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router';
import { describe, expect, it } from 'vitest';
import type { RelayPath, RelayRoute } from '@/api/relays';
import { classifyRelayOptions } from '@/components/engine-connections/relay-link';
import {
  type DraftChange,
  engineDraftChanges,
} from '@/views/node-details/components/engine-draft-diff';
import RelayChainStrip from './RelayChainStrip';
import {
  canProbeEntryToLanding,
  endpointText,
  findAffectedRelaysForDraftChanges,
  isNatMapped,
  isRelayAttention,
  isRelayPending,
  publicProbeDetailText,
  relayStatusLabel,
  relayTone,
  relayVerificationSteps,
  summarizeServiceRelays,
} from './relay-meta';

const basePath: RelayPath = {
  name: '香港 至 日本落地',
  engine_id: 'realm-hk',
  landing_engine_id: 'sb-jp',
  landing_service_id: 'svc-jp-1',
  version: 2,
  landing_revision: 4,
  public: { host: '203.0.113.10', port: 30001 },
  listen: { host: '0.0.0.0', port: 10080 },
  dial: { host: '198.51.100.20', port: 443 },
  landing_listen: { host: '::', port: 443 },
  landing_name: 'jp-vless-reality',
};

const basePublicProbe: NonNullable<RelayRoute['public_probe']> = {
  id: 'probe-1',
  revision: 3,
  endpoint: basePath.public,
  address: '203.0.113.10',
  state: 'passed',
  source: 'external',
  detail: '',
  at: '2026-11-28T10:01:00Z',
};

const baseRoute: RelayRoute = {
  id: 'relay-1',
  entry_node: 'node-hk',
  entry_name: 'hk-nat-01',
  draft: basePath,
  published: basePath,
  serving_path: basePath,
  serving_revision: 3,
  target_revision: 3,
  observed_revision: 3,
  observed_at: '2026-11-28T10:00:00Z',
  verified_at: '2026-11-28T10:01:00Z',
  public_stale: false,
  online: true,
  applied_running: true,
  cleanup_only: false,
  probe_capable: true,
  stopped_at: '',
  removed_at: '',
  task_id: 'task-1',
  task_state: 'succeeded',
  task_at: '2026-11-28T10:00:05Z',
  error_code: '',
  reason: 'available',
  can_manage: true,
  affected: ['香港 至 新加坡'],
  public_probe: basePublicProbe,
};

describe('relay-meta status & verification model', () => {
  it('detects NAT port mapping and formats IPv6 endpoints cleanly', () => {
    expect(isNatMapped(basePath)).toBe(true);
    expect(isNatMapped({ ...basePath, listen: { host: '0.0.0.0', port: 30001 } })).toBe(false);
    expect(endpointText({ host: '2001:db8::1', port: 10080 })).toBe('[2001:db8::1]:10080');
  });

  it('classifies healthy, pending, and attention routes accurately', () => {
    expect(relayStatusLabel(baseRoute)).toBe('可供订阅');
    expect(relayTone(baseRoute)).toBe('success');
    expect(isRelayPending(baseRoute)).toBe(false);
    expect(isRelayAttention(baseRoute)).toBe(false);

    const offlineAvailable: RelayRoute = { ...baseRoute, online: false };
    expect(relayTone(offlineAvailable)).toBe('warning');
    expect(isRelayAttention(offlineAvailable)).toBe(true);

    const checkingPublic: RelayRoute = {
      ...baseRoute,
      reason: 'awaiting_public',
      serving_revision: 0,
      serving_path: undefined,
      public_probe: { ...basePublicProbe, state: 'checking' },
    };
    expect(relayStatusLabel(checkingPublic)).toBe('公网检测中');
    expect(isRelayPending(checkingPublic)).toBe(true);
    expect(isRelayAttention(checkingPublic)).toBe(false);

    const failedApply: RelayRoute = {
      ...baseRoute,
      reason: 'awaiting_apply',
      applied_running: false,
      task_state: 'failed',
    };
    expect(relayStatusLabel(failedApply)).toBe('发布失败');
    expect(relayTone(failedApply)).toBe('danger');
    expect(isRelayPending(failedApply)).toBe(false);
    expect(isRelayAttention(failedApply)).toBe(true);

    const landingChanged: RelayRoute = {
      ...baseRoute,
      reason: 'landing_changed',
      serving_revision: 0,
      serving_path: undefined,
    };
    expect(relayStatusLabel(landingChanged)).toBe('落地连接已变化');
    expect(isRelayAttention(landingChanged)).toBe(true);
  });

  it('produces accurate 3-stage verification steps for healthy and degraded routes', () => {
    const okSteps = relayVerificationSteps(baseRoute);
    expect(okSteps.map((s) => s.state)).toEqual(['passed', 'passed', 'passed']);

    const failedPublic: RelayRoute = {
      ...baseRoute,
      reason: 'public_failed',
      serving_revision: 0,
      serving_path: undefined,
      public_probe: { ...basePublicProbe, state: 'failed', detail: 'refused' },
    };
    const steps = relayVerificationSteps(failedPublic);
    expect(steps.map((s) => s.state)).toEqual(['passed', 'passed', 'failed']);
    expect(steps[2].detail).toContain('拒绝了请求');

    const landingChangedSteps = relayVerificationSteps({
      ...baseRoute,
      reason: 'landing_changed',
      serving_revision: 0,
      serving_path: undefined,
    });
    expect(landingChangedSteps[1].state).toBe('failed');
    expect(landingChangedSteps[1].statusText).toBe('落地已变更');
  });

  it.each(['hysteria2', 'tuic'] as const)(
    'shows public QUIC checks for %s without claiming an Agent dial',
    (protocol) => {
      const path = { ...basePath, landing_protocol: protocol };
      const route = { ...baseRoute, published: path, serving_path: path };
      expect(canProbeEntryToLanding(route)).toBe(false);
      const [apply, dial, pub] = relayVerificationSteps(route);
      expect(apply.title).toBe('实例应用与运行');
      expect(dial.state).toBe('idle');
      expect(dial.detail).toContain('QUIC 验证');
      expect(pub.state).toBe('passed');
      expect(classifyRelayOptions([route], 'sb-jp', 'svc-jp-1')[0].caveat).toContain('QUIC 验证');
    },
  );

  it('explains the requirements for obfuscated Hysteria2 probes', () => {
    expect(publicProbeDetailText('obfs_requires_panel')).toContain('独立网络的 Panel');
    expect(publicProbeDetailText('quic_handshake')).toContain('落地证书');
  });

  it('summarizes multiple relays attached to a proxy service', () => {
    const summary = summarizeServiceRelays([
      baseRoute,
      { ...baseRoute, id: 'relay-2', reason: 'draft', target_revision: 0, published: undefined },
      { ...baseRoute, id: 'relay-3', reason: 'public_failed' },
    ]);
    expect(summary).toEqual({ total: 3, available: 1, pending: 1, attention: 1 });
  });

  it('keeps a new draft landing pending until the serving path switches', () => {
    const route = { ...baseRoute, draft: { ...basePath, landing_engine_id: 'another-engine' } };
    expect(summarizeServiceRelays([route])).toEqual({
      total: 1,
      available: 0,
      pending: 1,
      attention: 0,
    });
    expect(classifyRelayOptions([route], 'sb-jp', 'svc-jp-1')[0]?.selectable).toBe(true);
    expect(classifyRelayOptions([route], 'another-engine', 'svc-jp-1')[0]?.selectable).toBe(false);
  });

  it('identifies relays impacted by landing service draft changes and ignores benign edits', () => {
    const routes: RelayRoute[] = [
      baseRoute,
      {
        ...baseRoute,
        id: 'relay-removed',
        reason: 'disabled',
        removed_at: '2026-11-28T09:00:00Z',
      },
      {
        ...baseRoute,
        id: 'relay-other',
        serving_path: undefined,
        published: undefined,
        draft: { ...basePath, landing_service_id: 'svc-other' },
      },
    ];

    const benignChange: DraftChange[] = [
      {
        id: 'service-svc-jp-1',
        engineId: 'sb-jp',
        resource: 'service',
        resourceId: 'svc-jp-1',
        name: 'jp-vless-reality',
        kind: '修改',
        fields: [{ key: 'name', label: '名称', before: 'old', after: 'new' }],
      },
    ];
    expect(findAffectedRelaysForDraftChanges(routes, benignChange)).toEqual([]);

    const portChange: DraftChange[] = [
      {
        id: 'service-svc-jp-1',
        engineId: 'sb-jp',
        resource: 'service',
        resourceId: 'svc-jp-1',
        name: 'jp-vless-reality',
        kind: '修改',
        fields: [{ key: 'public_port', label: '公网端口', before: '443', after: '8443' }],
      },
    ];
    const portImpacts = findAffectedRelaysForDraftChanges(routes, portChange);
    expect(portImpacts).toHaveLength(1);
    expect(portImpacts[0].route.id).toBe('relay-1');
    expect(portImpacts[0].reason).toContain('公网端口');

    const deleteChange: DraftChange[] = [
      {
        id: 'service-svc-jp-1',
        engineId: 'sb-jp',
        resource: 'service',
        resourceId: 'svc-jp-1',
        name: 'jp-vless-reality',
        kind: '删除',
        fields: [{ key: 'listen_port', label: '监听端口', before: '443', after: '无' }],
      },
    ];
    const deleteImpacts = findAffectedRelaysForDraftChanges(routes, deleteChange);
    expect(deleteImpacts).toHaveLength(1);
    expect(deleteImpacts[0].changeKind).toBe('删除');
  });
});

it('matches real service diffs using both IDs, ignores manual rules and deduplicates paths', () => {
  const service = {
    id: basePath.landing_service_id,
    name: 'One',
    enabled: true,
    pending_delete: false,
    listen_host: '::',
    listen_port: 443,
    public_host: 'edge.example',
    public_port: 443,
    target_host: 'example.org',
    target_port: 443,
    server_name: 'example.org',
  };
  const saved = { version: 5, updated_at: '', updated_by: '', services: [service] };
  for (const [patch, count] of [
    [{ public_port: 8443 }, 1],
    [{ enabled: false }, 1],
    [{ pending_delete: true }, 1],
    [{ server_name: 'new.example.org' }, 1],
    [{ name: 'Two' }, 0],
  ] as const) {
    const next = { ...saved, services: [{ ...service, ...patch }] };
    const changes = engineDraftChanges(basePath.landing_engine_id, next, saved);
    const impact = findAffectedRelaysForDraftChanges([baseRoute, baseRoute], changes);
    expect(impact).toHaveLength(count);
    expect(
      findAffectedRelaysForDraftChanges([baseRoute], engineDraftChanges('other', next, saved)),
    ).toHaveLength(0);
    expect(
      findAffectedRelaysForDraftChanges(
        [baseRoute],
        changes.map((c) => ({ ...c, resource: 'rule' })),
      ),
    ).toHaveLength(0);
  }
});
describe('RelayChainStrip', () => {
  it('renders bidirectional links to entry node realm and landing proxy service with NAT badge', () => {
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <RelayChainStrip
          entryName="hk-nat-01"
          entryNodeId="node-hk"
          entryOnline
          publicEndpoint={basePath.public}
          listenEndpoint={basePath.listen}
          dialEndpoint={basePath.dial}
          landingName={basePath.landing_name}
          landingListen={basePath.landing_listen}
          landingEngineId={basePath.landing_engine_id}
          landingServiceId={basePath.landing_service_id}
          landingRevision={4}
        />
      </MemoryRouter>,
    );
    expect(html).toContain('NAT');
    expect(html).toContain('/nodes/node-hk?tab=engines&amp;engine=realm');
    expect(html).toContain('/proxy/services?service=sb-jp%2Fsvc-jp-1');
    expect(html).toContain('203.0.113.10:30001');
    expect(html).toContain('198.51.100.20:443');
  });

  it('hides landing link and indicates revoked export permission when cleanupOnly', () => {
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <RelayChainStrip
          entryName="hk-nat-01"
          entryNodeId="node-hk"
          publicEndpoint={basePath.public}
          listenEndpoint={basePath.listen}
          landingEngineId={basePath.landing_engine_id}
          landingServiceId={basePath.landing_service_id}
          cleanupOnly
        />
      </MemoryRouter>,
    );
    expect(html).toContain('导出权限已撤销');
    expect(html).not.toContain('/proxy/services?service=');
  });
});
