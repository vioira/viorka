import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router';
import { describe, expect, it, vi } from 'vitest';
import type { Session } from '@/api/auth';
import type { NodeRecord } from '@/api/nodes';
import type { TelemetryControl, TelemetrySnapshot } from '@/api/telemetry';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import type { useCategoryCatalog } from '@/components/node-classification';
import TCPProbeFields, { tcpProbeRows } from '@/components/tcp-probe-fields';
import NodeMonitoringSettings from './NodeMonitoringSettings';
import NodeSettings, { type SettingsSectionId } from './NodeSettings';

const adminSession: Session = {
  user: { id: 'admin-1', username: 'admin', role: 'admin' },
  csrf_token: 'test-token',
  expires_at: '2026-12-01T00:00:00Z',
};

const viewerSession: Session = {
  user: { id: 'viewer-1', username: 'viewer', role: 'viewer' },
  csrf_token: 'test-token',
  expires_at: '2026-12-01T00:00:00Z',
};

let currentSession = adminSession;

vi.mock('react-router', async () => {
  const actual = await vi.importActual('react-router');
  return {
    ...actual,
    useOutletContext: () => currentSession,
    useNavigate: () => vi.fn(),
  };
});

vi.mock('@/api/telemetry-settings', () => ({
  getTelemetrySettings: vi.fn().mockResolvedValue({
    desired: {
      revision: 2,
      log_level: 'warn',
      connection_mode: 'auto_http_wss',
      collection_seconds: 30,
      http_report_seconds: 60,
      wss_report_seconds: 2,
      tcp_probe: { use_global: true, targets: [], names: [] },
      traffic: {
        interfaces: 'eth0',
        reset_day: 1,
        reset_hour: 0,
        reset_minute: 0,
        timezone: 'UTC',
        billing_mode: 'both',
        quota_bytes: '0',
      },
    },
    status: { state: 'applied', result: { revision: 2, applied_revision: 2, state: 'applied' } },
  }),
  telemetrySettingsState: vi.fn().mockReturnValue('applied'),
}));

vi.mock('@/hooks/realtime', () => ({
  useServerEvent: vi.fn(),
  useRealtimeConnection: () => ({ initialized: true, enabled: false, generation: 0 }),
}));

const mockNode: NodeRecord = {
  id: 'node-hk-01',
  name: 'hk-cmi-edge-01',
  domain: 'hk.example.com',
  kind: 'vps',
  state: 'online',
  last_seen_at: '2026-11-27T00:00:00Z',
  os: 'Debian 12',
  arch: 'x86_64',
  agent_version: '0.14.2',
  billing: {
    revision: 1,
    price: '12.50',
    currency: 'USD',
    period_months: 1,
    expires_at: '2026-12-31T15:59:59Z',
  },
  categories: [
    { id: 'grp-1', kind: 'group', name: '亚太线路', shared: true },
    { id: 'tag-1', kind: 'tag', name: 'CN2 GIA', shared: false },
  ],
};

const mockCatalogState: ReturnType<typeof useCategoryCatalog> = {
  catalog: null,
  loading: false,
  refresh: vi.fn().mockResolvedValue(undefined),
  setCatalog: vi.fn(),
};

function renderSection(session: Session, section: SettingsSectionId, node = mockNode) {
  currentSession = session;
  return renderToStaticMarkup(
    <ToastStackProvider>
      <MemoryRouter>
        <NodeSettings
          id={node.id}
          active={true}
          node={node}
          session={session}
          negotiated={true}
          applied={{
            revision: 2,
            log_level: 'warn',
            connection_mode: 'auto_http_wss',
            collection_seconds: 30,
            http_report_seconds: 60,
            wss_report_seconds: 2,
          }}
          catalogState={mockCatalogState}
          onChanged={async () => {}}
          initialSection={section}
        />
      </MemoryRouter>
    </ToastStackProvider>,
  );
}

describe('NodeSettings view', () => {
  it('renders general identity, billing, and all 5 nav sections for admin', () => {
    const html = renderSection(adminSession, 'general');

    expect(html).toContain('常规与资产');
    expect(html).toContain('流量与配额');
    expect(html).toContain('监控与探测');
    expect(html).toContain('Agent 与运行');
    expect(html).toContain('凭据与安全');

    expect(html).toContain('节点标识与分类');
    expect(html).toContain('hk-cmi-edge-01');
    expect(html).toContain('节点域名');
    expect(html).toContain('hk.example.com');
    expect(html).toContain('亚太线路');
    expect(html).toContain('CN2 GIA');
    expect(html).toContain('node-hk-01');
    expect(html).toContain('费用与续期');
    expect(html).toContain('修改名称');
  });

  it('hides billing and security sections for viewer', () => {
    const html = renderSection(viewerSession, 'security');

    expect(html).not.toContain('凭据与安全');
    expect(html).not.toContain('费用与续期');
    expect(html).not.toContain('修改名称');
    expect(html).toContain('节点标识与分类');
  });

  it('renders traffic usage preview ahead of quota fields with calibration action', () => {
    const html = renderSection(adminSession, 'traffic');

    expect(html).toContain('同步状态与版本');
    expect(html).toContain('本周期用量预览');
    expect(html).toContain('校准本周期流量');
    expect(html).toContain('计费规则与统计网卡');
    expect(html).toContain('账期重置周期');
    expect(html.indexOf('本周期用量预览')).toBeLessThan(html.indexOf('计费规则与统计网卡'));
    expect(html).not.toContain('提交校准');
  });

  it('defaults to ICMP while the global probe settings are loading', () => {
    const html = renderSection(adminSession, 'monitoring');

    expect(html).toContain('同步状态与版本');
    expect(html).toContain('采集与上报频率');
    expect(html).toContain('标准平衡');
    expect(html).toContain('实时高频');
    expect(html).toContain('轻量节流');
    expect(html).toContain('线路延迟探测');
    expect(html).toContain('data-value="icmp" aria-pressed="true"');
    expect(html).toContain('data-value="tcp" aria-pressed="false"');
    expect(html).toContain('使用全局配置');
    expect(html).toContain('节点独立配置');
    expect(html).not.toContain('TCP 1 名称');
  });

  it('renders agent updates and log level together', () => {
    const html = renderSection(adminSession, 'agent');

    expect(html).toContain('同步状态与版本');
    expect(html).toContain('Agent 版本与更新');
    expect(html).toContain('自动更新 Agent');
    expect(html).toContain('节点运行日志等级');
    expect(html).toContain('WARN (推荐)');
  });

  it.each([
    ['freebsd', 'FreeBSD', 'sh install.sh install'],
    ['darwin', 'macOS', 'sh install.sh install'],
    ['windows', 'Windows', '.\\install.ps1 install'],
  ])('shows the local upgrade command for %s probes even offline', (os, label, command) => {
    const html = renderSection(adminSession, 'agent', { ...mockNode, os, state: 'offline' });
    expect(html).toContain('v0.14.2');
    expect(html).toContain(`${label} 探针仅支持本地升级`);
    expect(html).toContain(command);
    expect(html).not.toContain('最新稳定版');
    expect(html).not.toContain('上次检查');
    expect(html).not.toContain('自动更新 Agent');
    expect(html).not.toContain('立即更新');
    expect(html).not.toContain('保存下载方式');
  });

  it('offers local uninstall independently of enrollment to admins only', () => {
    for (const node of [mockNode, { ...mockNode, state: 'offline' as const, os: 'windows' }]) {
      const html = renderSection(adminSession, 'agent', node);
      expect(html).toContain('复制卸载命令');
      expect(html).toContain('保留本地配置、状态和代理服务');
      expect(html).not.toMatch(/aria-label="复制卸载命令"[^>]*disabled/);
      expect(html).not.toContain('生成安装命令');
      expect(renderSection(viewerSession, 'agent', node)).not.toContain('复制卸载命令');
    }
  });

  it('renders danger zone in isolated security section for admin', () => {
    const html = renderSection(adminSession, 'security');

    expect(html).toContain('节点凭据与生命周期');
    expect(html).toContain('重新签发注册令牌');
    expect(html).toContain('吊销 Agent 凭据');
    expect(html).toContain('从控制面移除节点');
  });
});

it('sets the probe method once for all node targets, including inherited targets', () => {
  const rows = tcpProbeRows(['icmp:a.example.com', 'b.example.com:8080', 'icmp:c.example.com']);
  const editor = renderToStaticMarkup(
    <TCPProbeFields rows={rows} disabled={false} onChange={() => {}} />,
  );
  expect(editor).not.toContain('>TCP<');
  expect(editor).not.toContain('>ICMP<');
  for (const tcp_global of [true, false]) {
    const html = renderToStaticMarkup(
      <NodeMonitoringSettings
        desired={{
          revision: 3,
          collection_seconds: 30,
          http_report_seconds: 60,
          wss_report_seconds: 2,
          connection_mode: 'auto_http_wss',
          tcp_probe: {
            targets: [],
            use_global: tcp_global,
            concurrency: 17,
            low_resource_concurrency: 4,
          },
        }}
        values={{
          probe_method: 'tcp',
          tcp_global,
          tcp_targets: rows,
          collection_seconds: '30',
          http_report_seconds: '60',
          wss_report_seconds: '2',
        }}
        admin
        disabled={false}
        onChange={() => {}}
      />,
    );
    expect(html.match(/data-value="tcp"/g)).toHaveLength(1);
    expect(html.match(/data-value="icmp"/g)).toHaveLength(1);
    expect(html).toContain('data-value="tcp" aria-pressed="true"');
    expect(html).toContain('data-value="icmp" aria-pressed="false"');
    expect(html).toContain('普通模式 17');
    expect(html).toContain('低资源模式 4');
    expect(html).toContain('系统设置 / 通用');
    expect(html).not.toContain('保存探测并发');
  }
});

it('separates the active target policy, draft selection and last observed probe round', () => {
  function render(
    probe_status?: TelemetryControl['probe_status'],
    last_probe?: TelemetrySnapshot['last_probe'],
    state = 'online',
    tcp_global = true,
  ) {
    return renderToStaticMarkup(
      <NodeMonitoringSettings
        node={{
          ...mockNode,
          state,
          engine_capable: true,
          engine_profile: 'realm',
          monitoring: {
            received_at: '',
            stale: false,
            history: [],
            telemetry_control: {
              mode: 'http',
              references: 0,
              lease_remaining_seconds: 0,
              probe_status,
            },
            telemetry: { last_probe } as TelemetrySnapshot,
          },
        }}
        desired={{
          revision: 3,
          collection_seconds: 30,
          http_report_seconds: 60,
          wss_report_seconds: 2,
          connection_mode: 'auto_http_wss',
          tcp_probe: { targets: ['a.example.com:443'], use_global: true },
        }}
        values={{
          probe_method: 'tcp',
          tcp_global,
          tcp_targets: tcpProbeRows(['a.example.com:443']),
          collection_seconds: '30',
          http_report_seconds: '60',
          wss_report_seconds: '2',
        }}
        admin
        disabled={false}
        onChange={() => {}}
      />,
    );
  }
  const old = render();
  expect(old).toContain('本地配置，数量未知');
  expect(old).toContain('单引擎模式保留本地目标');
  expect(old).not.toContain('a.example.com');
  const reportedGlobal = render({ source: 'global', count: 1 });
  expect(reportedGlobal).toContain('全局配置，1 个目标');
  expect(reportedGlobal).not.toContain('保留本地目标');
  const local = { source: 'local', count: 0 } as const;
  expect(render(local)).toContain('本地配置，没有目标');
  expect(render(local, undefined, 'offline')).not.toContain('本地配置，没有目标');
  const draft = render(local, undefined, 'online', false);
  expect(draft).toContain('本地配置，没有目标');
  expect(draft).toContain('a.example.com');
  const node = { source: 'node', count: 1 } as const;
  expect(render(node)).toContain('尚未收到目标记录');
  const failed = render(node, {
    sampled_at: '2026-01-01T00:00:00Z',
    count: 1,
    failed: 1,
    expired: true,
  });
  expect(failed).toContain('节点独立配置，1 个目标');
  expect(failed).toContain('已过期');
  expect(failed).toContain('全部探测失败');
});
