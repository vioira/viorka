import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it, vi } from 'vitest';
import { isAgentHealth, type TelemetryDiagnostics } from '@/api/agent-health';
import type { NodeRecord } from '@/api/nodes';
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
const render = (value: NodeRecord, admin = false) =>
  renderToStaticMarkup(
    <AgentHealth
      node={value}
      admin={admin}
      now={Date.parse(at)}
      stream="live"
      refresh={async () => {}}
      loading={false}
    />,
  );

describe('Agent health', () => {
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
