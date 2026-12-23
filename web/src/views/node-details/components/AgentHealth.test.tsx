import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it, vi } from 'vitest';
import { isAgentHealth, type TelemetryDiagnostics } from '@/api/agent-health';
import type { NodeRecord } from '@/api/nodes';
import type { TelemetryIP } from '@/api/telemetry';
import AgentHealth from './AgentHealth';

vi.mock('../use-overview-data', () => ({
  useEngineSummaries: () => ({
    engines: [
      {
        id: 'one',
        name: 'xray',
        ownership: 'managed',
        observed_at: '2026-12-01T01:00:00Z',
        status: 'running',
        published_revision: 1,
        observed_revision: 1,
        published_enabled_services: 3,
      },
    ],
    forbidden: false,
    loading: false,
  }),
}));
vi.mock('./MeterHealth', () => ({ default: () => <div>管理员计量</div> }));

const at = '2026-12-01T02:00:00Z';
const diagnostics: TelemetryDiagnostics = {
  mode: 'degraded',
  fast_error: false,
  full_error: false,
  ip_error: false,
  probe_error: false,
  traffic_save_error: true,
  send_error: 'overloaded',
  pending_samples: 7,
  pending_bytes: 2500,
  oldest_pending_seconds: 105,
  inflight_samples: 0,
  dropped_limit: 0,
  dropped_expired: 0,
  dropped_oversized: 0,
  dropped_unsupported: 0,
  retry_batches: 2,
  retry_samples: 15,
  acknowledged_samples: 17,
  limited_rounds: 0,
  buffer_bytes: 2500,
  buffer_samples: 7,
  buffer_limit_bytes: 524288,
  buffer_limit_samples: 512,
  estimated_report_bytes: 15000,
  report_budget_bytes: 524288,
  refusals: 3,
  base_wait_seconds: 100,
};
const health = {
  connected_at: at,
  heartbeat_at: at,
  diagnostics_enabled: true,
  diagnostics,
  capabilities: ['engine.manage.v9', 'agent.update.v1'],
};
const node = {
  id: 'n',
  kind: 'vps',
  state: 'online',
  last_seen_at: at,
  name: 'Demo',
  os: 'linux',
  arch: 'arm64',
  agent_version: '1.0.0',
  monitoring: { received_at: at, stale: true, history: [], agent_health: health },
  engine_capable: true,
  engine_profile: 'xray',
} satisfies NodeRecord;
const render = (value: NodeRecord, admin = false, stream = 'live') =>
  renderToStaticMarkup(
    <AgentHealth
      node={value}
      admin={admin}
      now={Date.parse(at)}
      stream={stream}
      refresh={async () => {}}
      loading={false}
    />,
  );

const ipAt = Date.parse(at) / 1000;
const v4 = { ipv4: '8.8.8.8', errors: ['ipv6_unavailable'] };
const v6 = { ipv6: '2606:4700:4700::1111', errors: ['ipv4_unavailable'] };
function withIP(
  ip?: Partial<TelemetryIP>,
  overrides: Partial<TelemetryDiagnostics> = {},
): NodeRecord {
  return {
    ...node,
    monitoring: {
      ...node.monitoring,
      stale: false,
      agent_health: {
        ...health,
        diagnostics: {
          ...diagnostics,
          mode: 'ordinary',
          send_error: undefined,
          traffic_save_error: false,
          ip_at: ipAt,
          ip_error: true,
          ...overrides,
        },
      },
      telemetry: {
        run_id: 'run',
        metrics_received_at: at,
        fast_received_at: at,
        full_received_at: at,
        public_ip_received_at: at,
        fast_stale: false,
        full_stale: false,
        public_ip_stale: false,
        sequence: 1,
        reset: false,
        points: [],
        fast: {
          sampled_at: at,
          sequence: '1',
          errors: [],
          elapsed_seconds: 1,
          interfaces: [],
          filter_revision: '1',
        },
        public_ip: ip && { sampled_at: at, sequence: '1', errors: [], ...ip },
      },
    },
  };
}

describe('Agent health', () => {
  it.each([true, false])(
    'reports the observed family on single-stack nodes (ip_error=%s)',
    (ip_error) => {
      for (const [ip, label] of [
        [v4, '仅采集到 IPv4'],
        [v6, '仅采集到 IPv6'],
      ] as const) {
        const html = render(withIP(ip, { ip_error }));
        expect(html).toContain(label);
        expect(html).toContain('采样有效');
        expect(html).not.toContain('部分采集异常');
      }
    },
  );
  it('keeps failures and expires old observations instead of masking a newer diagnostic', () => {
    const both = { ipv4: v4.ipv4, ipv6: v6.ipv6 };
    expect(render(withIP(both, { ip_error: false }))).toContain('IPv4 和 IPv6');
    const neither = render(withIP({ errors: ['ipv4_unavailable', 'ipv6_unavailable'] }));
    expect(neither).toContain('IPv4 和 IPv6 均未采集到');
    expect(neither).toContain('部分采集异常');
    for (const sample of [
      withIP(),
      withIP(both),
      withIP({ ...v4, sampled_at: '2026-12-01T01:50:00Z' }),
      withIP({ ...v4, sampled_at: '2026-12-01T02:00:01Z' }),
      withIP(v4, { ip_at: undefined }),
      withIP({ ...v4, errors: ['other_error'] }),
    ]) {
      const html = render(sample);
      expect(html).toContain('部分采集异常');
      expect(html).not.toContain('仅采集到');
    }
    expect(render(withIP(v4, { fast_error: true }))).toContain('部分采集异常');
    const cached = withIP({ ...v4, sampled_at: '2026-12-01T01:55:00Z' });
    expect(render(cached)).toContain('仅采集到 IPv4');
    if (!cached.monitoring?.telemetry) throw new Error('Missing telemetry fixture');
    cached.monitoring.telemetry.public_ip_stale = true;
    expect(render(cached)).toContain('部分采集异常');
    expect(render(cached)).not.toContain('仅采集到');
    expect(
      render(withIP({ ...v4, sampled_at: '2026-12-01T01:00:00Z' }, { ip_error: false })),
    ).toContain('采样过期');
  });
  it('distinguishes Realm admission from engine management, UDP, and an offline session', () => {
    const relay = { ...node, engine_profile: 'realm' as const };
    const capable = {
      ...relay,
      monitoring: {
        ...node.monitoring,
        agent_health: {
          ...health,
          capabilities: ['engine.manage.v9', 'engine.relay.admission.v1'],
        },
      },
    };
    expect(render(node)).not.toContain('中转逐线路准入');
    expect(render(capable)).toContain('已协商');
    expect(render(capable)).not.toContain('nf_conntrack');
    expect(render(capable, false, 'disconnected')).toContain('上次已协商');
    expect(render({ ...capable, state: 'offline' })).toContain('上次已协商');
    expect(render(relay, false, 'disconnected')).toContain('上次未协商');
    expect(render(relay, false, 'disconnected')).not.toContain('nf_conntrack');
    expect(render({ ...relay, engine_capable: false })).not.toContain('中转逐线路准入');
    const missing = render({
      ...relay,
      engine_profile: undefined,
      monitoring: {
        ...node.monitoring,
        agent_health: { ...health, capabilities: ['engine.manage.v9', 'engine.relay.udp.v1'] },
      },
    });
    for (const label of ['中转逐线路准入', '未协商', 'nf_conntrack', 'nftables', 'CAP_NET_ADMIN'])
      expect(missing).toContain(label);
    const offline = render({ ...relay, state: 'offline', monitoring: undefined });
    expect(offline).toContain('等待连接');
    expect(offline).not.toContain('nf_conntrack');
  });
  it('only reports dedicated metering for a negotiated session and diagnoses missing permissions', () => {
    const metering = {
      ...health,
      capabilities: ['engine.service.meter.v1'],
      service_meter: 'permission_denied' as const,
    };
    expect(isAgentHealth(metering)).toBe(true);
    expect(isAgentHealth({ ...metering, service_meter: 'raw error' })).toBe(false);
    expect(isAgentHealth({ ...metering, capabilities: ['engine.service.activity.v1'] })).toBe(
      false,
    );
    const html = render({ ...node, monitoring: { ...node.monitoring, agent_health: metering } });
    expect(html).toContain('独享服务计量');
    expect(html).toContain('NET_ADMIN');
    expect(render(node)).toContain('未协商，请检查 Agent 版本和遥测设置');
  });
  it('separates management, backoff and observed services', () => {
    const html = render(node);
    for (const label of [
      '已连接',
      '上报异常',
      '面板负载过高',
      '最近运行 3 项',
      '流量账本保存异常',
      '最近成功保存',
      '保存状态',
      '累计下载',
      '105 秒',
      '支持签名升级',
    ])
      expect(html).toContain(label);
    expect(html).not.toContain('管理员计量');
    expect(html).not.toContain('sing-box');
    expect(render(node, true)).toContain('管理员计量');
  });
  it('does not fabricate queue zeros or service failure for disconnected or legacy sessions', () => {
    const offline = render({
      ...node,
      state: 'offline',
      monitoring: { ...node.monitoring, agent_health: { diagnostics_enabled: false } },
    });
    expect(offline).toContain('未连接');
    expect(offline).toContain('最近运行 3 项');
    expect(offline).not.toContain('无积压');
    expect(
      render({
        ...node,
        monitoring: {
          ...node.monitoring,
          agent_health: { connected_at: at, diagnostics_enabled: false },
        },
      }),
    ).toContain('未协商运行诊断');
  });
  it('rejects malformed, missing and unnegotiated fields', () => {
    expect(isAgentHealth(health)).toBe(true);
    expect(isAgentHealth({ ...health, diagnostics_enabled: false })).toBe(false);
    for (const field of [
      { send_error: 'raw detail' },
      { mode: 'bogus' },
      { pending_bytes: -1 },
      { retry_batches: undefined },
      { fast_at: 0 },
      { full_error: 1 },
    ]) {
      expect(isAgentHealth({ ...health, diagnostics: { ...diagnostics, ...field } })).toBe(false);
    }
  });
});
