import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter, Outlet, Route, Routes } from 'react-router';
import { describe, expect, it, vi } from 'vitest';
import type { MetricTrends } from '@/api/metric-trends';
import { nodeTime } from '@/api/nodes';
import { applyStatusDelta, type StatusNode, type StatusPage } from '@/api/public-status';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import { MetricTrendView } from '@/views/nodes/components/NodeMetricHistory';
import DetailWorkspace from './components/DetailWorkspace';
import {
  assetCard,
  environmentGrid,
  observationToolbar,
  telemetryCard,
  telemetryGrid,
  trafficCard,
  trafficStats,
  workspaceGrid,
} from './components/detail-layout';
import LiveTelemetryStrip from './components/LiveTelemetryStrip';
import NodeCard from './components/NodeCard';
import NodeStatusDetail from './components/NodeStatusDetail';
import {
  bandwidthRates,
  bandwidthValue,
  countryBar,
  filterToolbar,
  nodeGrid,
  resourceGrid,
  summaryActionButton,
  summaryGrid,
  summaryValue,
} from './components/overview-layout';
import PublicDailyTraffic, { PublicDailyTrafficDays } from './components/PublicDailyTraffic';
import { PublicNodeSwitcherMenu } from './components/PublicNodeSwitcher';
import PublicNodeTags, { publicTagColor } from './components/PublicNodeTags';
import PublicStatusTable from './components/PublicStatusTable';
import PublicTCPProbes from './components/PublicTCPProbes';
import StatusOverview from './components/StatusOverview';
import { stamp } from './format';
import PublicStatus from './index';
import { OverviewCache } from './overview-cache';
import { statusMetricCharts, statusProbeHistoryBlocks } from './status-charts';

const now = Date.parse('2026-11-25T12:00:00Z');
const node: StatusNode = {
  id: 'n1',
  alias: 'Tokyo Edge',
  cpu_cores: 4,
  online: true,
  kind: 'vps',
  country: 'JP',
  subdivision: 'Tokyo',
  city: 'Chiyoda',
  os: 'Debian GNU/Linux 12',
  arch: 'amd64',
  group: '亚太优选',
  tags: ['CN2', 'IPv6'],
  ipv4: true,
  ipv6: true,
  ip_at: '2026-11-25T11:50:00Z',
  last_seen_at: '2026-11-25T11:59:50Z',
  uptime: 90060,
  uptime_at: '2026-11-25T11:59:50Z',
  price: '10',
  currency: 'USD',
  months: 1,
  expires: '2026-12-20T00:00:00Z',
  lifetime: { start: '2026-01-01T00:00:00Z', rx: '1000000000', tx: '2000000000', partial: false },
  daily: {
    day_start: '2026-11-25T00:00:00Z',
    day_end: '2026-11-26T00:00:00Z',
    rx_bytes: '500000000',
    tx_bytes: '800000000',
    sampled_at: '2026-11-25T11:59:50Z',
    quality: 0,
  },
  fast: {
    sampled_at: '2026-11-25T11:59:50Z',
    received_at: '2026-11-25T11:59:58Z',
    expires_at: '2026-11-25T12:05:00Z',
    cpu: 24.5,
    ram_used: '2000000000',
    ram_total: '8000000000',
    swap_used: '100000000',
    swap_total: '2000000000',
    rx: 1250000,
    tx: 2500000,
    tcp_inuse: '180',
    udp_inuse: '24',
    quota: '1000000000000',
    period_rx: '100000000000',
    period_tx: '200000000000',
    period_start: '2026-11-01T00:00:00Z',
    period_end: '2026-12-01T00:00:00Z',
    billing_mode: 'both',
  },
  full: {
    sampled_at: '2026-11-25T11:59:00Z',
    received_at: '2026-11-25T11:59:09Z',
    expires_at: '2026-11-25T12:02:00Z',
    stale: false,
    load1: 0.42,
    load5: 0.38,
    load15: 0.31,
    processes: '142',
    disk_used: '20000000000',
    disk_available: '60000000000',
    disk_total: '80000000000',
    disk_io: {
      read_bytes_per_second: 1024000,
      write_bytes_per_second: 512000,
      quality: [],
    },
  },
  lines: [
    {
      slot: 1,
      name: '电信直连',
      latest: { at: '2026-11-25T11:59:00Z', ping: 45.2, loss: 0 },
      history: [{ at: '2026-11-25T11:58:00Z', ping: 44.8, loss: 0 }],
    },
  ],
  speeds: [{ at: '2026-11-25T11:59:50Z', rx: 1250000, tx: 2500000 }],
};

const trendKey = (k: string) =>
  k === 'network'
    ? 'rx'
    : k === 'disk_io'
      ? 'disk_read'
      : k === 'load'
        ? 'load_one'
        : k === 'connections'
          ? 'tcp_sockets'
          : k;

const sampleTrends: MetricTrends = Object.fromEntries(
  ['cpu', 'memory', 'network', 'connections', 'load', 'disk', 'disk_io', 'processes'].map((k) => [
    k,
    {
      reset: true,
      period_seconds: 30,
      statistic: 'mean' as const,
      removed_ids: [],
      points: [
        {
          id: 'p1',
          at: '2026-11-25T11:59:00Z',
          source: 'history' as const,
          values: { [trendKey(k)]: 12 },
        },
      ],
    },
  ]),
);

const rates: StatusPage['rates'] = {
  day: '2026-11-25',
  quotes: { CNY: { date: '2026-11-25', rate: 7.2 } },
};

describe('公开节点状态详情与 8 图表复用', () => {
  it('将公开节点映射为完整的 8 项指标抬头并处理过期未知态', () => {
    const charts = statusMetricCharts(node, now);
    const visible = charts.filter((c) => !c.key.startsWith('disk_io') || c.key === 'disk_io');
    expect(visible.map((c) => c.key)).toEqual([
      'cpu',
      'memory',
      'network',
      'load',
      'connections',
      'disk',
      'disk_io',
      'processes',
    ]);
    expect(visible.find((c) => c.key === 'cpu')?.value).toBe('24.5%');
    expect(visible.find((c) => c.key === 'memory')?.detail).toContain('Swap');
    expect(visible.find((c) => c.key === 'connections')?.value).toBe('180 / 24');
    expect(visible.find((c) => c.key === 'processes')?.value).toBe('142');
    expect(visible.find((c) => c.key === 'disk_io')?.value).toContain('/s');

    const expired = statusMetricCharts(
      {
        ...node,
        online: false,
        fast: node.fast ? { ...node.fast, expires_at: '2026-11-25T11:00:00Z' } : null,
        full: node.full ? { ...node.full, stale: true } : null,
      },
      now,
    );
    expect(expired.find((c) => c.key === 'cpu')?.value).toBe('未知');
    expect(expired.find((c) => c.key === 'processes')?.value).toBe('未知');
  });

  it('管理连接离线时按采样有效期分别显示各方向带宽', () => {
    if (!node.fast) throw new Error('缺少快速采样');
    const offline = { ...node, online: false, fast: { ...node.fast, tx: null } };
    const bandwidth = (at: number) =>
      statusMetricCharts(offline, at).find((c) => c.key === 'network')?.value;
    expect(bandwidth(now)).toBe('1.2 MB/s / 未知');
    expect(bandwidth(Date.parse(offline.fast.expires_at))).toBe('未知 / 未知');
  });

  it('同一份快照的完整采样到期后转为未知', () => {
    if (!node.full) throw new Error('缺少完整采样');
    const expires = Date.parse(node.full.expires_at);
    const processes = (at: number) =>
      statusMetricCharts(node, at).find((c) => c.key === 'processes')?.value;
    expect(processes(expires - 1)).toBe('142');
    expect(processes(expires)).toBe('未知');
  });

  it('默认展示实时采样和全部系统曲线，历史链接按当前会话限制范围', () => {
    const render = (streamState: 'connected' | 'disabled', search = '', extendedHistory = false) =>
      renderToStaticMarkup(
        <MemoryRouter initialEntries={[`/status/n1${search}`]}>
          <ToastStackProvider>
            <NodeStatusDetail
              node={{ ...node, metric_trends: sampleTrends }}
              extendedHistory={extendedHistory}
              rates={rates}
              snapshotAt={new Date(now).toISOString()}
              now={now}
              streamState={streamState}
            />
          </ToastStackProvider>
        </MemoryRouter>,
      );
    const html = render('connected');
    for (const label of ['CPU', '负载', '连接数', '进程数']) {
      expect(html).toContain(`${label}实时采样`);
    }
    for (const range of ['1h', '6h', '24h']) {
      expect(html).toContain(`data-value="${range}" aria-pressed="false"`);
    }
    for (const range of ['2d', '7d']) {
      expect(html).toContain(`data-value="${range}" disabled=""`);
      const guest = render('connected', `?range=${range}`);
      expect(guest).toContain(`登录控制台后可查看近 ${range[0]} 天的数据`);
      expect(guest).not.toContain('刷新历史');
      expect(guest).not.toContain('aria-label="线路质量"');
      expect(guest).not.toContain('aria-label="资源趋势"');
      expect(guest).not.toContain('data-value="24h" aria-pressed="true"');
      expect(guest).not.toContain('暂停显示');
      const signedIn = render('connected', `?range=${range}`, true);
      expect(signedIn).toContain(`data-value="${range}" aria-pressed="true"`);
      expect(signedIn).toContain('刷新历史');
    }
    expect(html).toContain('网络实时采样');
    expect(html).toContain('24.5%');
    expect(html).toContain('暂停显示');
    expect(html).toContain('最近 10 分钟');
    expect(html).not.toContain('刷新历史');
    expect(render('disabled')).toContain('实时推送已关闭');
  });

  it('只有已授权的公开卡片与账期面板显示每日流量入口', () => {
    const render = (days: 0 | 7) =>
      renderToStaticMarkup(
        <MemoryRouter>
          <PublicDailyTrafficDays.Provider value={days}>
            <NodeCard node={node} now={now} snapshotAt={new Date(now).toISOString()} />
            <DetailWorkspace node={node} rates={rates} now={now} />
          </PublicDailyTrafficDays.Provider>
        </MemoryRouter>,
      );
    expect(renderToStaticMarkup(<PublicDailyTraffic node={node} />)).toBe('');
    expect(render(0)).not.toContain('的每日流量');
    const enabled = render(7);
    expect(enabled.split(`查看${node.alias}的每日流量`)).toHaveLength(3);
    expect(enabled).toContain('完整字节');
    expect(enabled).not.toContain('每日上下行流量');
  });

  it('账期面板的每日流量按钮独立于用量条、图例、统计口径和单位切换', () => {
    if (!node.fast) throw new Error('缺少账期流量采样');
    const html = renderToStaticMarkup(
      <PublicDailyTrafficDays.Provider value={7}>
        <DetailWorkspace
          node={{ ...node, fast: { ...node.fast, traffic_quality: ['partial'] } }}
          rates={rates}
          now={now}
        />
      </PublicDailyTrafficDays.Provider>,
    );
    expect(html).toContain(`aria-label="查看${node.alias}的每日流量"`);
    expect(html).toContain('>每日流量</span>');
    expect(html).not.toContain('after:inset-0');
    expect(html).toContain('查看流量统计口径说明');
    expect(html).toContain('>统计不完整</span>');
    expect(html).toContain('完整字节');
    expect(html).toContain('本期计费用量分类');
    expect(html).toContain('aria-label="下行（RX）,');
    expect(html).toContain('aria-label="上行（TX）,');
  });

  it('网卡身份变化仍显示无限额度节点已记录的双向计费用量，缺测不补零', () => {
    if (!node.fast) throw new Error('缺少账期流量采样');
    const fast = {
      ...node.fast,
      traffic_quality: ['identity_changed'],
      quota: '0',
      period_rx: '9305371',
      period_tx: '3939981',
    };
    const card = renderToStaticMarkup(
      <NodeCard node={{ ...node, fast }} now={now} snapshotAt={fast.sampled_at} link={false} />,
    );
    expect(card).toContain('12.6 MB / ♾️');
    expect(card).not.toContain('统计不完整');
    const render = (value: StatusNode['fast']) =>
      renderToStaticMarkup(
        <DetailWorkspace node={{ ...node, fast: value }} rates={rates} now={now} />,
      );
    const html = render(fast);
    expect(html).toContain('已用 12.6 MB');
    expect(html).toContain('无限额度');
    expect(html).toContain('统计不完整');
    expect(render({ ...fast, period_rx: '0', period_tx: '0' })).toContain('已用 0 B');
    const missing = render({ ...fast, period_tx: null });
    expect(missing).not.toContain('本期计费用量分类');
    expect(missing).toContain('>未知</strong>');
    expect(missing).toContain('网卡身份变化');
    const noQuota = render({ ...fast, quota: null });
    expect(noQuota).toContain('12.6 MB');
    expect(noQuota).toContain('额度未知');
  });

  it('节点卡片按有读数的已结束色块等权计算丢包率', () => {
    const snapshotAt = new Date(now).toISOString();
    const latest = { at: snapshotAt, ping: 28, loss: 0 };
    const render = (history: StatusNode['lines'][number]['history']) =>
      renderToStaticMarkup(
        <NodeCard
          node={{ ...node, lines: [{ ...node.lines[0], latest, history }] }}
          now={now}
          snapshotAt={snapshotAt}
          link={false}
        />,
      );
    const html = render([
      { at: '2026-11-25T11:54:00Z', ping: 12, loss: 16 },
      { at: '2026-11-25T11:55:00Z', ping: -1, loss: 100 },
      { at: '2026-11-25T11:59:00Z', ping: 24, loss: 0 },
    ]);
    expect(html).toContain('>50<span');
    expect(html).toContain('>28.0<span');
    expect(render([])).toMatch(/丢包率<\/span><span[^>]*>未知<\/span>/);
  });

  it('公开详情的末格只到最近已结束的边界，顶部延迟仍显示更新的探测', () => {
    const snapshotAt = '2026-11-25T17:06:30+08:00';
    const latest = { at: snapshotAt, ping: 28, loss: 0 };
    const line = { ...node.lines[0], latest, history: [] };
    const render = (historical: boolean) =>
      renderToStaticMarkup(
        <PublicTCPProbes
          node={{ ...node, lines: [line] }}
          snapshotAt={snapshotAt}
          range={historical ? '1h' : 'live'}
          history={
            historical
              ? {
                  start: '2026-11-25T16:06:30+08:00',
                  end: snapshotAt,
                  probe_period: 60,
                  lines: [
                    { ...line, latest: { ...latest, at: '2026-11-25T17:05:00+08:00', ping: 42 } },
                  ],
                  charts: {},
                }
              : null
          }
        />,
      );
    const lastInterval = `${nodeTime('2026-11-25T17:03:00+08:00')} 至 ${nodeTime('2026-11-25T17:06:00+08:00')}`;
    for (const historical of [false, true]) {
      const html = render(historical);
      expect(html).toContain(lastInterval);
      expect(html).toContain('>28.0<');
    }
  });

  it('七天色块保留查询起点的采样，隐藏尚未结束的末格', () => {
    const start = '2026-11-18T12:01:02.500Z';
    const end = '2026-11-25T12:01:02.500Z';
    const line = {
      ...node.lines[0],
      history: [
        { at: start, ping: 20, loss: 0 },
        { at: '2026-11-25T12:01:02.499Z', ping: -1, loss: 100 },
      ],
    };
    const { blocks, width } = statusProbeHistoryBlocks(line, start, end, 3600);
    expect(blocks[0]).toMatchObject({
      start: Date.parse(start) / 1000,
      point: { ping: 20, loss: 0 },
    });
    expect(blocks.at(-1)).toMatchObject({
      end: Math.floor(Date.parse(end) / 1000 / width) * width,
      point: undefined,
    });
    expect(blocks.slice(1).every((block, i) => block.start === blocks[i].end)).toBe(true);
  });

  it('聚合 延迟探测区间并保留全部失败状态', () => {
    const { blocks, summary } = statusProbeHistoryBlocks(
      {
        slot: 1,
        name: '线路 1',
        latest: { at: '2026-11-25T11:59:00Z', ping: -1, loss: 100 },
        history: [{ at: '2026-11-25T11:57:00Z', ping: -1, loss: 100 }],
      },
      '2026-11-25T11:00:00Z',
      '2026-11-25T12:00:00Z',
      60,
    );
    expect(blocks).toHaveLength(20);
    expect(summary).toEqual({ ping: -1, loss: 100 });
  });

  it('渲染重排后的实时体征条、详情工作区、线路质量与分层趋势布局', () => {
    const charts = statusMetricCharts(node, now);
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <ToastStackProvider>
          <PublicNodeSwitcherMenu
            current={node}
            directory={[node, { ...node, id: 'n2', alias: 'HK Edge' }]}
            onOpen={() => {}}
          />
          <LiveTelemetryStrip node={node} now={now} cpuPoints={sampleTrends.cpu.points} />
          <DetailWorkspace node={node} rates={rates} now={now} />
          <PublicTCPProbes
            node={node}
            snapshotAt="2026-11-25T12:00:00Z"
            range="7d"
            history={null}
          />
          <NodeStatusDetail
            streamState="connected"
            node={node}
            rates={rates}
            snapshotAt="2026-11-25T12:00:00Z"
            now={now}
          />
          <MetricTrendView
            title="资源历史趋势"
            headingLevel={2}
            range="1h"
            onRangeChange={() => {}}
            rangeOptions={[{ value: '1h', label: '1 小时' }]}
            charts={charts}
            trends={sampleTrends}
            statusText="测试窗口"
          />
        </ToastStackProvider>
      </MemoryRouter>,
    );
    expect(html).toContain('CPU 与负载');
    expect(html).toContain('内存与 Swap');
    expect(html).toContain('实时网络速率');
    expect(html).toContain('存储与磁盘 IO');
    expect(html).toContain('4 核');
    expect(html).toContain('TCP 180 / UDP 24');
    expect(html).toContain('快照最近 1 小时');
    expect(html).toContain('完整字节');
    expect(html).toContain('当前租用周期进度');
    expect(html).toContain('运行环境');
    expect(html).toContain('电信直连');
    expect(html).toContain('数据观测');
    expect(html).not.toContain('展开另外 3 项指标');
    expect(html).not.toContain('收起次级曲线');
    expect(html).toContain('上一节点：HK Edge');
    expect(html).toContain('aria-label="节点详情快捷导航"');
    expect(html).toContain('id="status-traffic"');
    expect(html).toContain('id="status-observation"');
    for (const label of [
      'CPU指标',
      '内存指标',
      '网络指标',
      '负载指标',
      '连接数指标',
      '文件系统容量指标',
      '磁盘 IO指标',
      '进程数指标',
    ]) {
      expect(html).toContain(label);
    }

    const expiredLiveHtml = renderToStaticMarkup(
      <LiveTelemetryStrip
        node={{
          ...node,
          online: false,
          fast: node.fast ? { ...node.fast, expires_at: '2026-11-25T11:00:00Z' } : null,
          full: node.full ? { ...node.full, stale: true } : null,
        }}
        now={now}
      />,
    );
    expect(expiredLiveHtml).toContain('CPU 采样已过期');
    expect(expiredLiveHtml).toContain('内存采样已过期');
    expect(expiredLiveHtml).toContain('磁盘采样已过期');

    const unregisteredHtml = renderToStaticMarkup(
      <MemoryRouter>
        <DetailWorkspace
          node={{ ...node, price: null, expires: null, months: null, cpu_cores: undefined }}
          rates={rates}
          now={now}
        />
      </MemoryRouter>,
    );
    expect(unregisteredHtml).toContain('免费');
    expect(unregisteredHtml).toContain('剩余租期估值 ¥0.00');
    expect(unregisteredHtml).not.toMatch(/汇率|切换显示币种|折合月付参考|未登记周期资费/);
    expect(unregisteredHtml).toContain('♾️');
  });

  it.each([
    ['99.99', '¥99.99', '入门'],
    ['100', '¥100.00', '标准'],
    ['1000', '¥1,000.00', '顶级'],
    ['10000', '¥10,000.00', '富佬'],
  ])('剩余租期估值 %s 元与未配置价格的节点合计后分档', (price, amount, grade) => {
    const nodes = [
      { ...node, price, currency: 'CNY', months: 12, expires: '2027-11-25T12:00:00Z' },
      { ...node, id: 'n2', price: null, currency: '', months: null, expires: null },
    ];
    const page = { at: new Date(now).toISOString(), live: true, rates, nodes };
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <StatusOverview page={page} now={now} />
      </MemoryRouter>,
    );
    const summary = html.split('</article>').find((part) => part.includes('资产概览'));
    expect(summary).toContain(summaryValue);
    expect(summary).toContain(amount);
    expect(summary).toContain(grade);
    expect(html).toContain(`¥${price} / 年`);
    expect(html).toContain('免费');
    expect(html).not.toMatch(/未计入|部分节点估值|12\s*个月|价格未登记/);
  });

  it('区分全部免费、估值缺失和未公开费用', () => {
    const free = { ...node, price: null, currency: '', months: null, expires: null };
    const paid = { ...node, id: 'n2', price: '120', months: 12 };
    const render = (nodes: StatusNode[], showBilling = true) =>
      renderToStaticMarkup(
        <MemoryRouter>
          <StatusOverview
            page={{
              at: new Date(now).toISOString(),
              live: true,
              rates: { day: '', quotes: null },
              nodes,
              show_billing: showBilling,
            }}
            now={now}
          />
        </MemoryRouter>,
      );
    const allFree = render([free]);
    expect(allFree).toContain('¥0.00');
    expect(allFree).toContain('入门');
    expect(allFree).not.toMatch(/未计入|部分节点估值|汇率日期/);
    const unknown = render([paid]);
    expect(unknown).toContain('暂无法估值');
    expect(unknown).toContain('$120 / 年');
    expect(unknown).not.toMatch(/入门|免费|¥0.00/);
    expect(render([free, paid])).toContain('部分节点估值');
    expect(render([free, paid], false)).not.toMatch(/资产概览|免费|\$120|续费提醒/);
  });

  it('混合币种按折算后的合计分档，仅显示实际使用的汇率日期', () => {
    const expires = '2027-11-25T12:00:00Z';
    const nodes = [
      { ...node, price: '120', months: 12, expires },
      { ...node, id: 'n2', price: '136', currency: 'CNY', months: 12, expires },
      { ...node, id: 'n3', price: '0', currency: 'EUR', months: 12, expires },
    ];
    const page = {
      at: new Date(now).toISOString(),
      live: true,
      rates: { ...rates, quotes: { ...rates.quotes, EUR: { date: '2026-11-24', rate: 0.85 } } },
      nodes,
    };
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <StatusOverview page={page} now={now} />
      </MemoryRouter>,
    );
    const summary = html.split('</article>').find((part) => part.includes('资产概览'));
    expect(summary).toContain('¥1,000.00');
    expect(summary).toContain('顶级');
    expect(summary).toContain('2026-11-25');
    expect(summary).not.toContain('2026-11-24');
  });

  it('节点详情使用符号和年、月单位', () => {
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <DetailWorkspace node={{ ...node, price: '120', months: 12 }} rates={rates} now={now} />
      </MemoryRouter>,
    );
    expect(html).toContain('$120 / 年');
    expect(html).toContain('$10 / 月');
    expect(html).not.toMatch(/12\s*个月|US\$/);
  });

  it.each([
    [184.5, 164.6, '349.1 KB/s', '轻载'],
    [584.2, 537, '1.1 MB/s', '活跃'],
    [0, 0, '0 B/s', '空闲'],
    [null, null, '—', '有读数 0/1'],
  ] as const)('带宽上下行 %s 和 %s KB/s 与分级使用独立布局', (tx, rx, total, grade) => {
    const fast = node.fast && {
      ...node.fast,
      tx: tx == null ? null : tx * 1024,
      rx: rx == null ? null : rx * 1024,
    };
    const page = { at: new Date(now).toISOString(), live: true, rates, nodes: [{ ...node, fast }] };
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <StatusOverview page={page} now={now} />
      </MemoryRouter>,
    );
    const card = html.split('</article>').find((part) => part.includes('aria-label="分级依据"'));
    expect(card).toContain(bandwidthValue);
    expect(card).toContain(bandwidthRates);
    const text = card?.replace(/<[^>]+>/g, '');
    expect(text).toContain(total);
    expect(text).toContain(grade);
    expect(text).toContain(`上行${tx == null ? '—' : tx === 0 ? '0 B/s' : `${tx} KB/s`}`);
    expect(text).toContain(`下行${rx == null ? '—' : rx === 0 ? '0 B/s' : `${rx} KB/s`}`);
  });

  it.each(['/', '/?view=table'])('回显 %s 时保留链接，等待新快照确认费用与到期信息', (url) => {
    const page = { at: new Date(now).toISOString(), live: true, rates, nodes: [node] };
    const render = (cached: boolean) =>
      renderToStaticMarkup(
        <MemoryRouter initialEntries={[url]}>
          <ToastStackProvider>
            <StatusOverview page={page} now={now} cached={cached} />
          </ToastStackProvider>
        </MemoryRouter>,
      );
    const pending = render(true);
    expect(pending).toContain('href="/status/n1"');
    expect(pending).toContain('等待同步');
    expect(pending).not.toContain('aria-label="续费提醒');
    expect(pending).not.toMatch(/\$10|剩余 25 天|永不过期|免费|入门|¥/);
    const confirmed = render(false);
    expect(confirmed).toContain('aria-label="续费提醒（0）"');
    const triggers = confirmed.match(/<button[^>]*aria-label="(?:分级依据|续费提醒[^"]*)"[^>]*>/g);
    expect(triggers).toHaveLength(2);
    for (const trigger of triggers ?? []) expect(trigger).toContain(summaryActionButton);
    expect(confirmed).toContain('剩余 25 天');
    if (url === '/') {
      expect(pending).toContain('>快照<');
      expect(confirmed).toContain('>实时<');
      expect(confirmed).toContain('$10 / 月');
    }
  });

  it('默认将离线节点排在最后，状态更新后同状态节点仍按发布顺序展示', () => {
    const page: StatusPage = {
      at: new Date(now).toISOString(),
      live: true,
      rates,
      nodes: [
        { ...node, id: 'd', online: false },
        { ...node, id: 'c', online: true },
        { ...node, id: 'b', online: false },
        { ...node, id: 'a', online: true },
      ],
    };
    const cardOrder = (snapshot: StatusPage) => {
      const html = renderToStaticMarkup(
        <MemoryRouter>
          <StatusOverview page={snapshot} now={now} />
        </MemoryRouter>,
      );
      return Array.from(html.matchAll(/href="\/status\/([^"]+)"/g), (match) => match[1]);
    };
    expect(cardOrder(page)).toEqual(['c', 'a', 'd', 'b']);
    const updated = applyStatusDelta(page, {
      at: new Date(now + 2000).toISOString(),
      nodes: { d: { online: true }, a: { online: false } },
    });
    expect(cardOrder(updated)).toEqual(['d', 'c', 'b', 'a']);
  });

  it.each([
    ['/?country=TW', 'TW'],
    ['/?view=table&country=HK', 'HK'],
    ['/?q=cnmo', 'MO'],
    ['/?q=中国台湾', 'TW'],
  ])('公开地区显示新代码，按原地区参数或显示名称搜索 %s', (url, expected) => {
    const nodes = ['TW', 'HK', 'MO', 'CN'].map((country) => ({
      ...node,
      id: country,
      country,
      alias: `节点-${country}`,
    }));
    const html = renderToStaticMarkup(
      <MemoryRouter initialEntries={[url]}>
        <ToastStackProvider>
          <StatusOverview
            page={{ at: new Date(now).toISOString(), live: true, rates, nodes }}
            now={now}
          />
        </ToastStackProvider>
      </MemoryRouter>,
    );
    for (const code of ['CNTW', 'CNHK', 'CNMO', 'CN']) expect(html).toContain(`>${code}<`);
    for (const item of nodes) expect(html.includes(item.alias)).toBe(item.country === expected);
  });

  describe('公开标签快捷筛选', () => {
    const label = 'A+B & #1, 家宽';
    const page: StatusPage = {
      at: new Date(now).toISOString(),
      live: true,
      rates,
      nodes: [
        { ...node, tags: [label, '', label, '纳泰云'] },
        { ...node, id: 'n2', alias: 'Tokyo B', tags: [label], online: false },
        { ...node, id: 'n3', alias: 'Tokyo C', tags: [`${label} Plus`] },
        { ...node, id: 'n4', alias: 'HK Edge', tags: [label], country: 'HK' },
      ],
    };
    const render = (filters: Record<string, string>, preview = false) =>
      renderToStaticMarkup(
        <MemoryRouter initialEntries={[`/?${new URLSearchParams(filters)}`]}>
          <ToastStackProvider>
            <StatusOverview page={page} now={now} preview={preview} />
          </ToastStackProvider>
        </MemoryRouter>,
      );
    const ids = (html: string) =>
      Array.from(html.matchAll(/data-node-id="([^"]+)"/g), (match) => match[1]);

    it('按名称分配分类色，同名标签只展示一次，费用不参与筛选', () => {
      const colors = ['家宽', '纳泰云', '三网精品'].map(publicTagColor);
      expect(colors).toEqual(['sky', 'violet', 'amber']);
      const html = render({ tag: '纳泰云' });
      expect(ids(html)).toEqual(['n1']);
      expect(html.match(/aria-label="按标签/g)).toHaveLength(2);
      expect(html).toMatch(/aria-pressed="true"[^>]*aria-label="按标签“纳泰云”筛选"/);
      expect(html).toContain('aria-label="清除标签筛选“纳泰云”"');
      expect(html).toContain('$10 / 月');
    });

    it.each(['cards', 'table'])('%s 精确匹配标签并叠加地区、分组、搜索和异常条件', (view) => {
      const filters = { view, tag: label, group: node.group, country: 'JP', q: 'Tokyo' };
      expect(ids(render(filters))).toEqual(['n1', 'n2']);
      expect(ids(render({ ...filters, abnormal: '1' }))).toEqual(['n2']);
      expect(ids(render({ view, q: '家宽', country: 'JP' }))).toEqual(['n1', 'n3', 'n2']);
      const empty = render({ view, tag: '已撤下' });
      expect(empty).toContain('清除标签筛选“已撤下”');
      expect(empty).toContain('重置筛选');
      expect(ids(empty)).toEqual([]);
    });

    it('详情链接仅替换来源标签，特殊字符按一个参数编码', () => {
      const html = renderToStaticMarkup(
        <MemoryRouter>
          <PublicNodeTags tags={[label]} listSearch="?country=JP&tag=old&sort=name" />
        </MemoryRouter>,
      );
      const href = html.match(/href="([^"]+)"/)?.[1]?.replaceAll('&amp;', '&');
      expect(href).toBe(`/?${new URLSearchParams({ country: 'JP', tag: label, sort: 'name' })}`);
    });

    it('编排预览不读取控制台的标签参数，也不启用节点跳转', () => {
      const html = render({ tag: '纳泰云' }, true);
      expect(ids(html)).toHaveLength(4);
      expect(html).toContain('按标签“纳泰云”筛选');
      expect(html).not.toMatch(/清除标签筛选|href="\/status\//);
    });
  });

  it('紧凑表格按 URL 筛选未知地区并保留页面排序', () => {
    const page: StatusPage = {
      at: new Date(now).toISOString(),
      live: true,
      rates,
      nodes: [
        { ...node, id: 'z', alias: 'Zurich', country: '' },
        node,
        { ...node, id: 'a', alias: 'Alpine', country: '' },
      ],
    };
    const html = renderToStaticMarkup(
      <MemoryRouter initialEntries={['/?view=table&country=&sort=name']}>
        <ToastStackProvider>
          <StatusOverview page={page} now={now} />
        </ToastStackProvider>
      </MemoryRouter>,
    );
    expect(Array.from(html.matchAll(/href="\/status\/([^"]+)"/g), (match) => match[1])).toEqual([
      'a',
      'z',
    ]);
    expect(html).not.toContain('data-has-sortable=');
    expect(html.match(/aria-label="地区筛选"/g)).toHaveLength(1);
    expect(html).toContain('选择列');
    expect(html).toContain('data-clickable="true"');
  });

  describe('紧凑表格', () => {
    function renderTable(
      overrides: Partial<StatusNode>,
      options: { link?: boolean; loading?: boolean; showBilling?: boolean | 'pending' } = {},
    ) {
      return renderToStaticMarkup(
        <MemoryRouter>
          <ToastStackProvider>
            <PublicStatusTable
              nodes={[{ ...node, ...overrides }]}
              now={now}
              showBilling
              {...options}
            />
          </ToastStackProvider>
        </MemoryRouter>,
      );
    }

    it('刷新保留节点锚点和原生链接，编排预览不启用整行导航', () => {
      const current = renderTable({ id: 'zone/a' }, { loading: true });
      expect(current).toContain('data-node-id="zone/a"');
      expect(current).toContain('href="/status/zone%2Fa"');
      expect(current).toContain('正在刷新公开节点状态表');
      expect(current).not.toContain('data-placeholder="loading"');
      const preview = renderTable({}, { link: false });
      expect(preview).toContain(node.alias);
      expect(preview).not.toContain('href="/status/');
      expect(preview).not.toContain('data-clickable');
    });

    it('区分单向缺测和零速率，管理连接离线时仍按快速采样的有效期判断带宽', () => {
      if (!node.fast) throw new Error('缺少快速采样');
      const fast = { ...node.fast, rx: null, tx: 0 };
      const current = renderTable({ online: false, fast, uptime: 312 });
      const text = current.replace(/<[^>]+>/g, '');
      expect(text).toContain('上次运行 5 分钟');
      expect(text).toContain('上行0 B/s下行—');
      const expired = renderTable({ fast: { ...fast, expires_at: new Date(now).toISOString() } });
      expect(expired).toContain('采样过期');
      expect(expired).toContain('查看上次采样');
      expect(expired).toContain('上次 24.5%');
      expect(expired).not.toContain('0 B/s');
    });

    it('只合并相同容量单位，缺少账期时单独显示累计量及缺口', () => {
      if (!node.fast || !node.lifetime) throw new Error('缺少流量采样');
      const html = renderTable({
        fast: { ...node.fast, ram_used: '536870912', ram_total: '4294967296', period_end: null },
        lifetime: { ...node.lifetime, partial: true },
      });
      expect(html).toContain('512 MB / 4 GB');
      expect(html).toContain('18.6 / 74.5 GB');
      expect(html).toContain('累计 2.8 GB');
      expect(html).toContain('记录不完整');
      expect(html).not.toContain('配额已用');
    });

    it('费用隐藏时移除到期列，重新确认前不输出到期时间或剩余天数', () => {
      if (!node.expires) throw new Error('缺少到期时间');
      const hidden = renderTable({}, { showBilling: false });
      expect(hidden).not.toContain('expiresSort');
      const pending = renderTable({}, { showBilling: 'pending' });
      expect(pending).toContain('待同步');
      for (const html of [hidden, pending]) {
        expect(html).not.toContain('剩余 25 天');
        expect(html).not.toContain(stamp(node.expires));
      }
    });
  });

  it('慢采样过期或主动标记失效时，表格保留上次采样时间并标记磁盘与负载', () => {
    for (const overrides of [{ stale: true }, { expires_at: new Date(now - 1).toISOString() }]) {
      const html = renderToStaticMarkup(
        <MemoryRouter initialEntries={['/?view=table&abnormal=1']}>
          <ToastStackProvider>
            <StatusOverview
              page={{
                at: new Date(now).toISOString(),
                live: true,
                rates,
                nodes: [{ ...node, full: node.full && { ...node.full, ...overrides } }],
              }}
              now={now}
            />
          </ToastStackProvider>
        </MemoryRouter>,
      );
      expect(html).toContain('磁盘采样已过期');
      expect(html).toContain('负载采样已过期，上次 0.42');
      expect(html).toContain(stamp('2026-11-25T11:59:09Z'));
      expect(html).toContain('24.5%');
      expect(html).not.toContain('负载 0.42 / 4 核');
    }
  });

  it('没有公开节点时渲染空状态卡片，不显示空汇总与空筛选条', () => {
    const emptyHtml = renderToStaticMarkup(
      <MemoryRouter>
        <StatusOverview
          page={{
            title: 'Acme Edge',
            show_billing: false,
            at: new Date(now).toISOString(),
            live: true,
            nodes: [],
            rates,
          }}
          now={now}
        />
      </MemoryRouter>,
    );
    expect(emptyHtml).toContain('暂无公开节点');
    expect(emptyHtml).not.toContain('在线节点');
    expect(emptyHtml).not.toContain('aria-label="公开分组"');
    expect(emptyHtml).not.toContain('aria-label="地区筛选"');
  });

  it('无命名分组时隐藏冗余的公开分组条，有分组时展示全部与分组项', () => {
    const ungroupedHtml = renderToStaticMarkup(
      <MemoryRouter>
        <StatusOverview
          page={{
            at: new Date(now).toISOString(),
            live: true,
            rates,
            nodes: [{ ...node, id: 'u1', group: '', online: false }],
          }}
          now={now}
        />
      </MemoryRouter>,
    );
    expect(ungroupedHtml).not.toContain('aria-label="公开分组"');
    expect(ungroupedHtml).toContain('aria-label="仅看离线/异常 (1)"');

    const groupedHtml = renderToStaticMarkup(
      <MemoryRouter>
        <StatusOverview
          page={{
            at: new Date(now).toISOString(),
            live: true,
            rates,
            nodes: [{ ...node, id: 'g1', group: '香港专线' }],
          }}
          now={now}
        />
      </MemoryRouter>,
    );
    expect(groupedHtml).toContain('aria-label="公开分组"');
    expect(groupedHtml).toContain('>全部<');
    expect(groupedHtml).toContain('>香港专线<');
  });

  function renderPendingStatus(url: string, cache?: OverviewCache) {
    return renderToStaticMarkup(
      <MemoryRouter initialEntries={[url]}>
        <ToastStackProvider>
          <Routes>
            <Route element={<Outlet context={cache} />}>
              <Route path="/" element={<PublicStatus />} />
              <Route path="/status/:nodeId" element={<PublicStatus />} />
            </Route>
          </Routes>
        </ToastStackProvider>
      </MemoryRouter>,
    );
  }

  it('详情按快速指标接收时间计时，单独显示和清除时钟偏差', () => {
    const clock = vi.spyOn(Date, 'now').mockReturnValue(now);
    try {
      const cache = new OverviewCache();
      const page = {
        at: new Date(now).toISOString(),
        live: true,
        rates,
        nodes: [{ ...node, clock_skew_seconds: -9 }],
      };
      const render = (value: StatusPage) => {
        cache.save(value);
        return renderPendingStatus('/status/n1', cache);
      };
      const html = render(page);
      expect(html).toContain('接收 2 秒前');
      expect(html).toContain('节点时钟比面板慢约 9 秒');
      const corrected = applyStatusDelta(page, {
        at: page.at,
        nodes: { n1: { clock_skew_seconds: null } },
      });
      expect(render(corrected)).not.toContain('节点时钟比面板');
      expect(render(corrected)).toContain('接收 2 秒前');
      expect(render({ ...page, nodes: [{ ...node, fast: null }] })).toContain('接收 51 秒前');
      expect(render({ ...page, nodes: [{ ...node, fast: null, full: null }] })).toContain(
        '等待采样',
      );
      if (!node.fast) throw new Error('缺少快速采样');
      const legacy = { ...node, fast: { ...node.fast, received_at: undefined } };
      expect(render({ ...page, nodes: [legacy] })).toContain('接收时间未知');
      expect(render({ ...page, nodes: [{ ...page.nodes[0], online: false }] })).not.toContain(
        '节点时钟比面板',
      );
    } finally {
      clock.mockRestore();
    }
  });

  it('首页首屏按汇总、筛选和节点布局预留空间，不显示空态或虚构节点', () => {
    const html = renderPendingStatus('/');
    expect(html.match(/aria-label="正在读取节点状态"/g)).toHaveLength(1);
    expect(html).toContain('aria-busy="true"');
    expect(html).toContain('inert=""');
    for (const layout of [
      summaryGrid(true),
      summaryValue,
      bandwidthValue,
      bandwidthRates,
      filterToolbar,
      countryBar,
      nodeGrid,
      resourceGrid,
    ]) {
      expect(html).toContain(layout);
    }
    expect(html).not.toContain('暂无公开节点');
    expect(html).not.toContain('href="/status/');
    expect(html).not.toContain('<table');
  });

  it('首页通过链接进入紧凑视图时直接显示表格骨架', () => {
    const html = renderPendingStatus('/?view=table');
    expect(html).toContain(summaryGrid(true));
    expect(html).toContain('公开节点状态表');
    expect(html).toContain('data-placeholder="loading"');
    expect(html).not.toContain(nodeGrid);
    expect(html).not.toContain('暂无数据');
  });

  it('列表页顶栏渲染 Logo、面板标题、图标刷新按钮与控制台入口', () => {
    const html = renderPendingStatus('/');
    expect(html).toContain('src="/image/viorka.svg"');
    expect(html).toContain('>Viorka</h1>');
    expect(html).not.toContain('>节点状态</h1>');
    expect(html).toContain('aria-label="刷新状态"');
    expect(html).not.toContain('>刷新状态<');
    expect(html).toContain('href="/overview"');
    expect(html).toContain('aria-label="进入控制台"');
  });

  it('仅公开首页的卡片和表格视图在页脚链接到 Viorka 仓库', () => {
    for (const url of ['/', '/?view=table']) {
      const html = renderPendingStatus(url);
      const footer = html.match(/<footer\b[^>]*>(.*?)<\/footer>/)?.[1];
      expect(footer).toMatch(/^Powered by <a [^>]*>Viorka<\/a>$/);
      expect(footer).toContain('href="https://github.com/vioira/viorka"');
      expect(footer).toContain('target="_blank"');
      expect(footer).toContain('rel="noopener noreferrer"');
    }
    expect(renderPendingStatus('/status/n1')).not.toContain('Powered by');
  });

  it('直接打开详情时按体征、流量、资产和观测布局占位，保留顶栏操作', () => {
    const html = renderPendingStatus('/status/n-1');
    expect(html.match(/aria-label="正在读取节点状态"/g)).toHaveLength(1);
    expect(html.split(telemetryCard).length - 1).toBe(4);
    for (const layout of [
      telemetryGrid,
      workspaceGrid,
      trafficCard,
      trafficStats,
      assetCard,
      environmentGrid,
      observationToolbar,
    ]) {
      expect(html).toContain(layout);
    }
    expect(html).not.toMatch(/租用与费用|免费|等待 CPU 采样|尚未配置探测线路/);
    expect(html).not.toContain(summaryGrid(true));
    expect(html).toContain('aria-label="刷新状态"');
    expect(html).not.toContain('>刷新状态<');
    expect(html).toContain('href="/overview"');
    expect(html).toContain('aria-label="进入控制台"');
  });

  it.each([true, false])('从总览进入详情只为未确认的部分占位，公开费用 %s', (showBilling) => {
    const cache = new OverviewCache();
    cache.save({
      at: new Date(now).toISOString(),
      live: true,
      show_billing: showBilling,
      nodes: [node],
      rates,
    });
    const html = renderPendingStatus('/status/n1?range=1h', cache);
    expect(html).toContain('Tokyo Edge');
    expect(html).toContain('同步中');
    expect(html).toContain('aria-label="实时体征概览"');
    expect(html.split(telemetryGrid).length - 1).toBe(1);
    const placeholder = html.split('aria-label="正在读取节点观测数据"')[1];
    expect(placeholder).toContain('aria-busy="true"');
    expect(placeholder).toContain('inert=""');
    expect(placeholder).toContain(workspaceGrid);
    expect(placeholder).toContain(environmentGrid);
    expect(placeholder).toContain(observationToolbar);
    expect(placeholder.includes('租用与费用')).toBe(showBilling);
    expect(placeholder).not.toMatch(/<button|<a |免费|永不过期|电信直连|暂停显示/);
  });

  it('同步失败时保留缓存体征和离线提示，移除占位且不显示未确认的数据', () => {
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <ToastStackProvider>
          <NodeStatusDetail
            node={{ ...node, online: false }}
            rates={rates}
            snapshotAt={new Date(now).toISOString()}
            snapshotState="cached"
            now={now}
            streamState="disconnected"
          />
        </ToastStackProvider>
      </MemoryRouter>,
    );
    expect(html).toContain('当前节点管理连接离线');
    expect(html).toContain('24.5%');
    expect(html).not.toContain('正在读取节点观测数据');
    expect(html).not.toContain(workspaceGrid);
    expect(html).not.toContain('电信直连');
  });
});
