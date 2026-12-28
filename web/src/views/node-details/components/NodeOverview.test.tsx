import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router';
import { describe, expect, it, vi } from 'vitest';
import type { EngineSummary } from '@/api/engines';
import type { MetricSummary } from '@/api/metric-summary';
import type { NodeRecord } from '@/api/nodes';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import { useOverviewData } from '../use-overview-data';
import NodeOverview from './NodeOverview';

vi.mock('../use-overview-data', () => ({ useOverviewData: vi.fn() }));
vi.mock('@/views/nodes/components/TCPProbeQuality', () => ({
  default: ({ onDetails, onConfigure }: { onDetails?: () => void; onConfigure?: () => void }) => (
    <section
      data-testid="tcp-probe-quality"
      data-has-details={String(Boolean(onDetails))}
      data-has-configure={String(Boolean(onConfigure))}
    >
      线路质量占位
    </section>
  ),
}));

const NOW = Date.parse('2026-12-04T08:00:00Z');

const preview: MetricSummary = {
  received_at: '2026-12-04T07:59:48Z',
  expires_at: '2026-12-04T08:00:15Z',
  full_expires_at: '2026-12-04T08:01:00Z',
  cpu: 0,
  memory: 37.5,
  ram_used: '1610612736',
  ram_total: '4294967296',
  load_1: 0,
  load_5: 0.12,
  load_15: 0.25,
  disk_used: '350',
  disk_available: '650',
  disk_total: '1200',
  period_rx_bytes: '1073741824',
  period_tx_bytes: '2147483648',
  traffic_billing_mode: 'outbound',
  quota_bytes: '10737418240',
  // This expiry only concerns the separate daily traffic sample.
  traffic_expires_at: '2026-12-04T07:50:00Z',
};

const sampleEngines: EngineSummary[] = [
  {
    id: 'eng-sb',
    node_id: 'node-jp-01',
    name: 'sing-box',
    version: '1.14.5',
    ownership: 'managed',
    status: 'running',
    observed_at: '2026-12-04T07:59:50Z',
    run_intent: 'running',
    desired_revision: 3,
    observed_revision: 3,
    published_revision: 3,
    published_enabled_services: 4,
    draft_version: 3,
    service_count: 4,
    external_connectivity: 'ok',
  },
  {
    id: 'eng-xr',
    node_id: 'node-jp-01',
    name: 'xray',
    version: '26.10.31',
    ownership: 'external',
    status: 'running',
    observed_at: '2026-12-04T07:59:50Z',
    run_intent: 'running',
    desired_revision: 1,
    observed_revision: 1,
    published_revision: 1,
    published_enabled_services: 0,
    draft_version: 1,
    service_count: 0,
    external_connectivity: 'unknown',
    last_error: 'engine_external',
  },
];

const sampleNode: NodeRecord = {
  id: 'node-jp-01',
  name: 'jp-tyo-edge-01',
  domain: 'tyo.example.com',
  kind: 'vps',
  state: 'online',
  engine_capable: true,
  last_seen_at: '2026-12-04T07:59:55Z',
  os: 'Debian 12',
  arch: 'x86_64',
  cpu_cores: 4,
  agent_version: '0.15.0',
  uptime_seconds: 1_234_567,
  uptime_sampled_at: '2026-12-04T07:58:00Z',
  location: { country_code: 'JP', subdivision: 'Tokyo', city: 'Tokyo' },
  inventory: {
    sampled_at: '2026-12-04T07:55:00Z',
    os_id: 'debian',
    os_name: 'Debian GNU/Linux 12 (bookworm)',
    os_version: '12',
    public_ipv4: '203.0.113.10',
    public_ipv6: '2001:db8::10',
    errors: [],
  },
  billing: {
    revision: 2,
    price: '12.00',
    currency: 'USD',
    period_months: 1,
    expires_at: '2026-12-09T08:00:00Z',
  },
  categories: [
    { id: 'grp-1', kind: 'group', name: '日本东京', shared: true },
    { id: 'tag-1', kind: 'tag', name: '软银直连', shared: false },
  ],
  monitoring: {
    stale: false,
    received_at: '2026-12-04T07:59:55Z',
    history: [],
    telemetry: {
      run_id: 'run-1',
      metrics_received_at: '2026-12-04T07:59:55Z',
      fast_received_at: '2026-12-04T07:59:55Z',
      full_received_at: '2026-12-04T07:59:30Z',
      public_ip_received_at: '2026-12-04T07:55:00Z',
      fast_stale: false,
      full_stale: false,
      public_ip_stale: false,
      sequence: 1,
      reset: false,
      points: [],
      fast: {
        sequence: '1',
        sampled_at: '2026-12-04T07:59:55Z',
        elapsed_seconds: 2,
        filter_revision: '1',
        cpu_percent: 24.5,
        ram_used: '1073741824',
        ram_total: '4294967296',
        swap_used: '0',
        swap_total: '0',
        tcp_inuse: '128',
        udp_inuse: '24',
        interfaces: [
          {
            ifindex: '2',
            name: 'eth0',
            rx_bytes: '1000000',
            tx_bytes: '500000',
            rx_bytes_per_second: 12_500_000,
            tx_bytes_per_second: 6_250_000,
            quality: [],
          },
        ],
        errors: [],
      },
      full: {
        sequence: '1',
        sampled_at: '2026-12-04T07:59:30Z',
        elapsed_seconds: 30,
        load_1: 0.42,
        load_5: 0.35,
        load_15: 0.28,
        disk_used: '10000000000',
        disk_total: '50000000000',
        disk_available: '40000000000',
        processes: '96',
        errors: [],
      },
    },
  },
};

function renderOverview(
  props: Partial<Parameters<typeof NodeOverview>[0]> = {},
  overviewData: ReturnType<typeof useOverviewData> = {
    history: undefined,
    engines: sampleEngines,
    forbidden: false,
    loading: false,
    refresh: vi.fn(),
  },
) {
  vi.mocked(useOverviewData).mockReturnValue(overviewData);
  return renderToStaticMarkup(
    <ToastStackProvider>
      <MemoryRouter>
        <NodeOverview
          node={sampleNode}
          admin
          now={NOW}
          onRefresh={async () => {}}
          onSelectTab={vi.fn()}
          {...props}
        />
      </MemoryRouter>
    </ToastStackProvider>,
  );
}

describe('NodeOverview view', () => {
  const metadata = { ...sampleNode, monitoring: undefined };

  it('renders measured zeroes and the correct billing direction from a warm list', () => {
    const html = renderOverview({ node: metadata, initialMetrics: preview, loading: true });
    expect(html).toContain('列表快照');
    expect(html).toContain('>0.0%<');
    expect(html).toContain('0.00 / 0.12 / 0.25');
    expect(html).toContain('>37.5%<');
    expect(html).toContain('1.5 GB / 4 GB');
    expect(html).toContain('>35.0%<');
    expect(html).toContain('已用 2 GB，额度 10 GB');
    expect(html).not.toContain('GB / 10 GB');
    expect(html).not.toContain('接收 1 GB');
    expect(html).toContain('正在读取网络速率');
    expect(html).not.toMatch(/正在读取CPU|等待有效采样|未知 \/ 未知/);
  });

  it('expires fast and full groups independently and retains valid partial information', () => {
    const props = { node: metadata, initialMetrics: preview, loading: true };
    const onlyFull = renderOverview({ ...props, now: Date.parse(preview.expires_at) });
    expect(onlyFull).toContain('正在读取CPU');
    expect(onlyFull).toContain('正在读取内存');
    expect(onlyFull).toContain('正在读取当月流量');
    expect(onlyFull).toContain('0.00 / 0.12 / 0.25');
    expect(onlyFull).toContain('>35.0%<');
    expect(onlyFull).not.toContain('已用 2 GB');

    const onlyFast = renderOverview({
      ...props,
      initialMetrics: {
        ...preview,
        full_expires_at: undefined,
        quota_bytes: '0',
        period_tx_bytes: '0',
      },
    });
    expect(onlyFast).toContain('>37.5%<');
    expect(onlyFast).toContain('正在读取文件系统');
    expect(onlyFast).not.toContain('0.00 / 0.12');
    expect(onlyFast).toContain('已用 0 B，无限额度');
    expect(onlyFast).not.toContain('正在读取当月流量');
    const expired = renderOverview({ ...props, now: NOW + 60_000 });
    expect(expired).toContain('正在读取指标');
    expect(expired).not.toMatch(/列表快照|>0\.0%<|>35\.0%<|>37\.5%<|已用 2 GB/);
  });

  it('shows a known allowance without counting missing traffic and preserves overage details', () => {
    const initialMetrics = { ...preview, traffic_billing_mode: 'both' as const };
    const partial = renderOverview({
      node: metadata,
      loading: true,
      initialMetrics: { ...initialMetrics, period_tx_bytes: undefined },
    });
    expect(partial).toContain('正在读取当月流量');
    expect(partial).toContain('额度 10 GB');
    expect(partial).not.toContain('当月计费流量');
    const over = renderOverview({
      node: metadata,
      loading: true,
      initialMetrics: { ...initialMetrics, quota_bytes: '1073741824' },
    });
    expect(over).toContain('已用 3 GB，额度 1 GB');
    expect(over).toContain('已超出 2 GB');
    expect(over).toContain('GB / 1 GB');
  });

  it('never backfills a reset, offline node or failed measurement from the list', () => {
    const empty = { history: [], stale: false, received_at: preview.received_at };
    for (const node of [
      { ...metadata, state: 'offline' },
      { ...metadata, monitoring: empty },
      { ...metadata, state: 'pending' },
    ]) {
      const html = renderOverview({ node, initialMetrics: preview });
      expect(html).toContain('暂无采样');
      expect(html).not.toMatch(/列表快照|>0\.0%<|>35\.0%<|>37\.5%<|已用 2 GB|未知 \/ 未知/);
    }
    const telemetry = sampleNode.monitoring?.telemetry;
    if (!telemetry?.fast || !telemetry.full) throw new Error('Expected test samples');
    const node = {
      ...metadata,
      monitoring: {
        ...empty,
        telemetry: {
          ...telemetry,
          fast: { ...telemetry.fast, errors: ['cpu_unavailable', 'memory_unavailable'] },
          full: { ...telemetry.full, errors: ['disk_unavailable', 'load_unavailable'] },
        },
      },
    };
    expect(renderOverview({ node, initialMetrics: preview })).not.toMatch(
      /列表快照|>24\.5%<|>37\.5%<|>20\.0%<|0.42 \/ 0.35|>0\.0%<|已用 2 GB/,
    );
  });

  it('keeps readings in place during refresh and identifies stale measurements', () => {
    const html = renderOverview({ loading: true, initialMetrics: preview });
    expect(html).toContain('>24.5%<');
    expect(html).toContain('>25.0%<');
    expect(html).toContain('>20.0%<');
    expect(html).toContain('11.9 MB/s');
    expect(html).not.toMatch(/正在读取CPU|列表快照|已用 2 GB/);
    const offline = renderOverview({ node: { ...sampleNode, state: 'offline' } });
    expect(offline).toContain('采样已过期');
    expect(offline).toContain('>24.5%<');
    expect(offline).not.toContain('11.9 MB/s');
  });

  it('shows a measured bar until the latest run has two adjacent historical minutes', () => {
    const history = (minutes: number[]) => ({
      period_seconds: 60,
      points: minutes.map((minute) => {
        const at = new Date(NOW + minute * 60_000).toISOString();
        return { at, last_sample_at: at, stats: { cpu: { count: 1, sum: 12, max: 12 } } };
      }),
    });
    const data = { engines: sampleEngines, loading: false, forbidden: false, refresh: vi.fn() };
    const gap = renderOverview({}, { ...data, history: history([-5, -4, -2]) });
    expect(gap).toContain('aria-label="CPU 使用率"');
    expect(gap).not.toContain('CPU最近 10 分钟');
    const joined = renderOverview({}, { ...data, history: history([-5, -4, -2, -1]) });
    expect(joined).toContain('CPU最近 10 分钟，查看采样值');
    expect(joined).toContain('aria-valuemax="2"');
    expect(joined).not.toContain('aria-label="CPU 使用率"');
    expect(joined).toContain('aria-label="内存使用率"');
  });

  it('labels the panel receipt separately from an ahead node clock', () => {
    const monitoring = sampleNode.monitoring;
    const telemetry = monitoring?.telemetry;
    if (!monitoring || !telemetry?.fast) throw new Error('missing fast sample');
    const received = '2026-12-04T07:59:40Z';
    const node = {
      ...sampleNode,
      monitoring: {
        ...monitoring,
        telemetry: { ...telemetry, fast_received_at: received },
        telemetry_control: {
          mode: 'realtime' as const,
          references: 1,
          lease_remaining_seconds: 60,
          clock_skew_seconds: 15,
        },
      },
    };
    const html = renderOverview({ node });
    const time = new Intl.DateTimeFormat('zh-CN', {
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
      hourCycle: 'h23',
    }).format(new Date(received));
    expect(html).toContain(`面板接收 ${time}`);
    expect(html).toContain('节点时钟比面板快约 15 秒');
    expect(renderOverview({ node: { ...node, state: 'offline' } })).not.toContain('节点时钟比面板');
  });

  it('shows the full node region without repeating the city alias', () => {
    const location = { country_code: 'HK', subdivision: '香港', city: 'Hong Kong' };
    const html = renderOverview({ node: { ...sampleNode, location } });
    expect(html).toContain('>中国香港</span>');
    expect(html).not.toContain('中国香港 Hong Kong');
  });

  it('excludes paused listeners and does not guess the count during a mask change', () => {
    const data = {
      history: undefined,
      engines: [{ ...sampleEngines[0], quota_pauses: { svc: 'exhausted' } }],
      forbidden: false,
      loading: false,
      refresh: vi.fn(),
    };
    const partial = renderOverview({}, data);
    expect(partial).toContain('运行中，部分入口因配额暂停');
    expect(partial).toContain('3 运行服务');
    const pending = renderOverview(
      {},
      { ...data, engines: [{ ...data.engines[0], quota_sync_pending: true }] },
    );
    expect(pending).toContain('配额保护待同步');
    expect(pending).not.toContain('3 运行服务');
  });
  it('renders identity copyable endpoints, 4 resource cards, live network stats, interactive engines, billing urgency, and node profile', () => {
    const html = renderOverview();

    // Identity strip + one-tap copyable endpoints + categories
    expect(html).toContain('管理连接在线');
    expect(html).not.toContain('可管理引擎');
    expect(html).toContain('公网 VPS');
    expect(html).toContain('203.0.113.10');
    expect(html).toContain('2001:db8::10');
    expect(html).toContain('tyo.example.com');
    expect(html).toContain('复制公网 IPv4 203.0.113.10');
    expect(html).toContain('复制公网 IPv6 2001:db8::10');
    expect(html).toContain('复制节点域名 tyo.example.com');
    expect(html).toContain('日本东京');
    expect(html).toContain('软银直连');

    // Preserved 4 resource cards
    expect(html).toContain('aria-label="CPU"');
    expect(html).toContain('aria-label="内存"');
    expect(html).toContain('aria-label="文件系统"');
    expect(html).toContain('aria-label="当月流量"');

    // Network trend header + live rates + sockets + TCP probe actions
    expect(html).toContain('网络趋势');
    expect(html).toContain('11.9 MB/s');
    expect(html).toContain('6 MB/s');
    expect(html).toContain('TCP 128 / UDP 24');
    expect(html).toContain('暂停显示');
    expect(html).toContain('全部指标');
    expect(html).toContain('data-has-details="true"');
    expect(html).toContain('data-has-configure="true"');

    // Interactive engines with explicit status, version, ownership, and service count
    expect(html).toContain('sing-box');
    expect(html).toContain('v1.14.5');
    expect(html).toContain('运行中');
    expect(html).toContain('4 运行服务');
    expect(html).toContain('xray');
    expect(html).toContain('第三方');
    expect(html).toContain('归属冲突');
    expect(html).toContain('realm');
    expect(html).toContain('未安装');

    // Billing with urgency badge (5 days remaining) and admin edit button
    expect(html).toContain('费用与续期');
    expect(html).toContain('>$12<');
    expect(html).toContain('剩余 5 天');
    expect(html).toContain('编辑账期');

    // Node profile with copyable Node ID & Agent version management jump
    expect(html).toContain('节点档案');
    expect(html).toContain('复制节点 ID');
    expect(html).toContain('node-jp-01');
    expect(html).toContain('Debian GNU/Linux 12 (bookworm)');
    expect(html).toContain('x86_64 / 4 核');
    expect(html).toContain('v0.15.0');
    expect(html).toContain('版本管理');
  });

  it('uses the annual unit in both the price and the settlement description', () => {
    const billing = { revision: 2, price: '120', currency: 'USD', period_months: 12 } as const;
    const html = renderOverview({ node: { ...sampleNode, billing } });
    expect(html).toContain('>$120<');
    expect(html).toContain('/ 年');
    expect(html).toContain('每年结算一次');
    expect(html).not.toMatch(/12\s*个月/);
  });

  it.each([{ price: '0.00', currency: 'USD', period_months: 12 }, {}] as const)(
    'shows %o as free without estimates and preserves expiry',
    (fee) => {
      const billing = { revision: 2, expires_at: sampleNode.billing?.expires_at, ...fee };
      const html = renderOverview({ node: { ...sampleNode, billing } });

      expect(html).toContain('免费');
      expect(html).not.toContain('$0');
      expect(html).not.toContain('/ 年');
      expect(html).not.toContain('结算一次');
      expect(html).toContain('剩余 5 天');
    },
  );

  it('hides admin-only edit and configure shortcuts for non-admin users', () => {
    const html = renderOverview({ admin: false });

    expect(html).not.toContain('编辑账期');
    expect(html).toContain('data-has-configure="false"');
    expect(html).toContain('data-has-details="true"');
  });

  it('keeps engine history and live monitoring without claiming running services on probe nodes', () => {
    const html = renderOverview({ node: { ...sampleNode, engine_capable: false } });
    expect(html).not.toContain('无引擎管理');
    expect(html).toContain('管理连接在线');
    expect(html).toContain('11.9 MB/s');
    expect(html).toContain('查看 sing-box 历史记录');
    expect(html).toContain('v1.14.5');
    expect(html).not.toContain('节点离线');
    expect(html).not.toContain('4 运行服务');
    expect(html).not.toContain('管理引擎');
    expect(html).not.toContain('未安装');
  });

  it('does not fabricate live throughput or confirmed service counts when offline', () => {
    const html = renderOverview({
      node: { ...sampleNode, state: 'offline' },
    });

    expect(html).toContain('管理连接离线');
    expect(html).not.toContain('可管理引擎');
    expect(html).not.toContain('11.9 MB/s');
    expect(html).toContain('节点离线，状态待确认');
  });

  it('renders not-found, loading skeleton, and unknown states cleanly when node is absent', () => {
    const missingHtml = renderOverview({ node: null, missing: true });
    expect(missingHtml).toContain('节点不存在或已被移除');
    expect(missingHtml).toContain('返回节点列表');

    const loadingHtml = renderOverview({ node: null, loading: true });
    expect(loadingHtml).toContain('正在读取节点概览');
    for (const label of ['CPU', '内存', '文件系统', '当月流量']) {
      expect(loadingHtml).toContain(`aria-label="正在读取${label}"`);
    }
    expect(loadingHtml).not.toMatch(/每日流量|未知|暂无采样|0\.0%|等待采样/);
    expect(loadingHtml).not.toContain('节点详情尚未读取');

    const unknownHtml = renderOverview({ node: null, loading: false, missing: false });
    expect(unknownHtml).toContain('节点详情尚未读取');
    expect(unknownHtml).toContain('重新读取');
  });

  it('renders forbidden empty state when user lacks node engine permission', () => {
    const html = renderOverview(
      {},
      { history: undefined, engines: null, forbidden: true, loading: false, refresh: vi.fn() },
    );
    expect(html).toContain('没有此节点的引擎访问权限');
  });

  it('renders cgroup and agent resource budgets inside a structured card with usage ratio and stale badge', () => {
    const baseMonitoring = sampleNode.monitoring;
    const baseTelemetry = baseMonitoring?.telemetry;
    const baseFull = baseTelemetry?.full;
    if (!baseMonitoring || !baseTelemetry || !baseFull) throw new Error('missing fixture');

    const html = renderOverview({
      node: {
        ...sampleNode,
        monitoring: {
          ...baseMonitoring,
          telemetry: {
            ...baseTelemetry,
            full_stale: true,
            full: {
              ...baseFull,
              resources: {
                memory: { scope: 'group', current: '144100000' },
                pids: { scope: 'group', current: '15', max: '4698' },
                agent_rss_bytes: '26000000',
              },
            },
          },
        },
      },
    });

    expect(html).toContain('控制组与 Agent 资源');
    expect(html.indexOf('data-testid="tcp-probe-quality"')).toBeLessThan(
      html.indexOf('控制组与 Agent 资源'),
    );
    expect(html).toContain('资源采样已过期');
    expect(html).toContain('Agent 控制组内存');
    expect(html).toContain('137.4 MB');
    expect(html).toContain('可见层级无限额');
    expect(html).toContain('Agent 控制组 PID');
    expect(html).toContain('4,698');
    expect(html).toContain('0.3%');
    expect(html).toContain('Agent RSS');
    expect(html).toContain('24.8 MB');
  });
});
