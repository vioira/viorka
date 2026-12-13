import { renderToStaticMarkup } from 'react-dom/server';
import { createMemoryRouter, Outlet, RouterProvider } from 'react-router';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { Session } from '@/api/auth';
import type { Overview, OverviewTraffic } from '@/api/overview';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import { useOverview } from '../use-overview';
import OverviewPage from './Overview';
import { protocolMeta } from './overview-format';

vi.mock('../use-overview', () => ({ useOverview: vi.fn() }));

const adminSession: Session = {
  csrf_token: 'csrf',
  expires_at: '2026-12-31T00:00:00Z',
  user: { id: 'admin-1', username: 'admin', role: 'admin' },
};

const viewerSession: Session = {
  csrf_token: 'csrf',
  expires_at: '2026-12-31T00:00:00Z',
  user: { id: 'viewer-1', username: 'viewer', role: 'viewer' },
};

const sampleOverview = {
  nodes: 12,
  online: 11,
  offline: 1,
  pending: 0,
  disabled: 0,
  services: 28,
  synced: 26,
  pending_services: 1,
  failed_services: 1,
  tasks: {
    since: '2026-12-04T15:00:00Z',
    until: '2026-12-05T15:00:00Z',
    total: 50,
    succeeded: 48,
    failed: 2,
    active: 0,
    success_rate: 96,
  },
  attention: [
    {
      node_id: 'kr-1',
      title: 'KR-Seoul 离线',
      detail: '节点上的服务状态待确认',
      tone: 'danger',
      category: 'node',
      route: '/nodes/kr-1',
    },
    {
      node_id: '',
      title: '证书 *.edge.viorka.net 即将过期',
      detail: '剩余 6 天到期',
      tone: 'warning',
      category: 'lifecycle',
      route: '/proxy/certificates',
    },
  ],
  throughput: {
    rx_bytes_per_second: 50_000_000,
    tx_bytes_per_second: 20_000_000,
    reporting_nodes: 11,
    online_nodes: 11,
  },
  protocols: [
    { protocol: 'vless', count: 16 },
    { protocol: 'hysteria2', count: 8 },
    { protocol: 'shadowsocks', count: 4 },
  ],
  relays: { total: 4, passed: 3, failed: 1, pending: 0, stopped: 0, note: 'SH-NAT 公网探测失败' },
  certificates: {
    total: 3,
    expiring_soon: 1,
    expired: 0,
    nearest_name: '*.edge.viorka.net',
    nearest_days: 6,
    scan_error_count: 0,
  },
  agents: { total: 12, up_to_date: 10, updatable: 2, latest_version: 'v0.18.2' },
  billing: { tracked_nodes: 8, expiring_7d: 2, expired: 0 },
  members: {
    total: 32,
    healthy: 28,
    quota: 2,
    attention: 1,
    inactive: 1,
    total_used_bytes: 1_500_000_000_000,
    fetches_24h: 210,
    clients: [
      { format: 'mihomo', count: 120 },
      { format: 'shadowrocket', count: 90 },
    ],
    top_members: [
      {
        id: 'm1',
        username: 'alice',
        used_bytes: 180_000_000_000,
        limit_bytes: 200_000_000_000,
        status: 'active',
        kind: 'subscription',
      },
    ],
  },
  recent_tasks: [
    {
      id: 't1',
      node_id: 'jp-1',
      node_name: 'Tokyo-01',
      operation: 'engine.apply',
      operation_name: '应用引擎配置',
      state: 'succeeded',
      updated_at: '2026-12-05T14:20:00Z',
    },
  ],
  recent_audit: [
    {
      id: 'a1',
      actor: 'admin',
      action: 'engine.apply',
      action_label: '应用引擎配置',
      resource_type: 'engine',
      resource_id: 'e1',
      created_at: '2026-12-05T14:20:00Z',
    },
  ],
} satisfies Overview;

const sampleTraffic: OverviewTraffic = {
  start: '2026-11-29T00:00:00Z',
  end: '2026-12-05T15:00:00Z',
  timezone: 'Asia/Shanghai',
  expected_nodes: 12,
  rx_bytes: '520000000000',
  tx_bytes: '310000000000',
  partial: false,
  points: [
    {
      date: '2026-12-04',
      rx_bytes: '80000000000',
      tx_bytes: '45000000000',
      reporting_nodes: 12,
      partial: false,
      sampled_at: '2026-12-05T00:00:00Z',
    },
    {
      date: '2026-12-05',
      rx_bytes: null,
      tx_bytes: null,
      reporting_nodes: 0,
      partial: true,
      sampled_at: '',
    },
  ],
  top_nodes: [
    {
      node_id: 'jp-1',
      name: 'Tokyo-01',
      country_code: 'JP',
      state: 'online',
      rx_bytes: '200000000000',
      tx_bytes: '100000000000',
      quota_used_bytes: '1500000000000',
      quota_limit_bytes: '2000000000000',
    },
  ],
};

function renderOverview(session: Session) {
  const router = createMemoryRouter(
    [
      {
        path: '/',
        element: <Outlet context={session} />,
        children: [{ index: true, element: <OverviewPage /> }],
      },
    ],
    { initialEntries: ['/'] },
  );
  return renderToStaticMarkup(
    <ToastStackProvider>
      <RouterProvider router={router} />
    </ToastStackProvider>,
  );
}

describe('OverviewPage redesign', () => {
  beforeEach(() => {
    vi.resetAllMocks();
  });

  it.each([false, true])('keeps refresh icon-only while loading is %s', (loading) => {
    vi.mocked(useOverview).mockReturnValue({
      preview: false,
      overview: sampleOverview,
      traffic: sampleTraffic,
      loading,
      trafficLoading: false,
      refresh: vi.fn(),
    });

    const html = renderOverview(adminSession);
    const button = html.match(/<button[^>]*aria-label="刷新总览"[^>]*>.*?<\/button>/s)?.[0];
    expect(button).toContain('type="button"');
    expect(button).toContain('lucide-refresh-cw');
    expect(button?.replace(/<[^>]+>/g, '')).toBe('');
    expect(button?.includes('aria-busy="true"')).toBe(loading);
    expect(html).toContain('添加节点');
  });

  it('keeps cached attention labels visible without guessing a destination', () => {
    vi.mocked(useOverview).mockReturnValue({
      preview: true,
      overview: sampleOverview,
      traffic: sampleTraffic,
      loading: true,
      trafficLoading: true,
      refresh: vi.fn(),
    });
    const html = renderOverview(adminSession);
    expect(html).toContain('SH-NAT 公网探测失败');
    expect(html).not.toContain('前往处理');
  });

  it('renders executive insights for admin without the legacy node list', () => {
    vi.mocked(useOverview).mockReturnValue({
      preview: false,
      overview: sampleOverview,
      traffic: sampleTraffic,
      loading: false,
      trafficLoading: false,
      refresh: vi.fn(),
    });

    const html = renderOverview(adminSession);
    expect(html).not.toContain('查看全部节点');
    expect(html).toContain('在线节点');
    expect(html).toContain('代理与中转');
    expect(html).toContain('订阅成员');
    expect(html).toContain('实时聚合吞吐');
    expect(html).toContain('47.7 MB/s');
    expect(html).toContain('协议与中转健康');
    expect(html).toContain('VLESS REALITY');
    expect(html).toContain('SH-NAT 公网探测失败');
    expect(html).toContain('运维与资产周期');
    expect(html).toContain('*.edge.viorka.net');
    expect(html).toContain('2 台可升级至 v0.18.2');
    expect(html).toContain('订阅与控制面动态');
    expect(html).toContain('alice');
    expect(html).toContain('Mihomo');
  });

  it('hides admin-only member widgets for viewer role and shows task metrics', () => {
    vi.mocked(useOverview).mockReturnValue({
      preview: false,
      overview: { ...sampleOverview, members: undefined, recent_audit: undefined },
      traffic: sampleTraffic,
      loading: false,
      trafficLoading: false,
      refresh: vi.fn(),
    });

    const html = renderOverview(viewerSession);
    expect(html).not.toContain('订阅成员');
    expect(html).toContain('任务成功率');
    expect(html).toContain('近期任务动态');
    expect(html).toContain('应用引擎配置');
    expect(html).not.toContain('成员额度');
  });

  it('shows unknown versions, valid certificates under a day, and incomplete fetch counts', () => {
    const { members, certificates } = sampleOverview;
    vi.mocked(useOverview).mockReturnValue({
      preview: false,
      overview: {
        ...sampleOverview,
        agents: { total: 12, up_to_date: 0, updatable: 0 },
        certificates: { ...certificates, nearest_days: 0 },
        members: { ...members, fetches_24h_partial: true },
      },
      traffic: sampleTraffic,
      loading: false,
      trafficLoading: false,
      refresh: vi.fn(),
    });

    const html = renderOverview(adminSession);
    expect(html).toContain('12 台版本状态未知');
    expect(html).not.toContain('已注册节点版本同步良好');
    expect(html).toContain('最近到期 *.edge.viorka.net（不足 1 天）');
    expect(html).toContain('近 24 小时订阅拉取（部分）');
  });

  it('links the offline count badge to /nodes?state=offline without nesting anchors', () => {
    vi.mocked(useOverview).mockReturnValue({
      preview: false,
      overview: sampleOverview,
      traffic: sampleTraffic,
      loading: false,
      trafficLoading: false,
      refresh: vi.fn(),
    });

    const html = renderOverview(adminSession);
    expect(html).toContain('href="/nodes?state=online"');
    expect(html).toContain('aria-label="在线节点"');
    const offlineLink = html.match(/<a\b[^>]*href="\/nodes\?state=offline"[^>]*>[\s\S]*?<\/a>/);
    expect(offlineLink?.[0]).toContain('aria-label="查看 1 台离线节点"');
    expect(offlineLink?.[0]).toContain('1 台离线');
    expect(html).not.toMatch(/<a\b[^>]*>(?:(?!<\/a>)[\s\S])*<a\b/);

    vi.mocked(useOverview).mockReturnValue({
      preview: false,
      overview: { ...sampleOverview, online: 12, offline: 0 },
      traffic: sampleTraffic,
      loading: false,
      trafficLoading: false,
      refresh: vi.fn(),
    });

    const allOnlineHtml = renderOverview(adminSession);
    expect(allOnlineHtml).toContain('全部在线');
    expect(allOnlineHtml).not.toContain('href="/nodes?state=offline"');
  });

  it.each([
    [0, 0, 0, 0, '', ''],
    [0, 0, 1, 0, 'pending', '1 台待注册'],
    [0, 0, 0, 2, 'disabled', '2 台已禁用'],
    [1, 0, 2, 3, 'pending', '2 台待注册'],
    [2, 1, 2, 3, 'offline', '1 台离线'],
  ] as const)(
    'matches the node filters for %i online, %i offline, %i pending and %i disabled',
    (online, offline, pending, disabled, state, text) => {
      vi.mocked(useOverview).mockReturnValue({
        preview: false,
        overview: {
          ...sampleOverview,
          nodes: online + offline + pending + disabled,
          online,
          offline,
          pending,
          disabled,
        },
        loading: false,
        trafficLoading: false,
        traffic: sampleTraffic,
        refresh: vi.fn(),
      });
      const html = renderOverview(adminSession);
      expect(html).not.toContain('全部在线');
      expect(html).toContain('href="/nodes?state=online"');
      if (state) {
        expect(html).toContain(`href="/nodes?state=${state}"`);
        expect(html).toContain(`aria-label="查看 ${text}节点"`);
      }
    },
  );

  it('formats protocol metadata accurately', () => {
    expect(protocolMeta('tuic').label).toBe('TUIC v5');
  });
});
