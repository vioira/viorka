import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router';
import { expect, it } from 'vitest';
import type { DailyTraffic, TelemetrySnapshot } from '@/api/telemetry';
import { defaultTrafficSettings } from '@/api/traffic';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import { nodeDailyTraffic } from '@/components/node-inventory';
import type { ListedNode } from '@/hooks/use-nodes';
import DailyTrafficSummary from './DailyTrafficSummary';
import TelemetryMonitoring from './TelemetryMonitoring';

const now = Date.parse('2026-11-13T12:00:00Z');
const telemetry = {
  settings: {
    traffic: { billing_mode: 'both', quota_bytes: '5368709120' },
    http_report_seconds: 60,
    collection_seconds: 5,
  },
  daily_traffic: {
    day_start: '2026-11-13T00:00:00Z',
    day_end: '2026-11-14T00:00:00Z',
    sampled_at: '2026-11-13T12:00:00Z',
    rx_bytes: '8589934592',
    tx_bytes: '2147483648',
    quality: 3,
    revision: 2,
  },
} as TelemetrySnapshot;

it('shows persisted daily counters and billing mode', () => {
  const html = renderToStaticMarkup(
    <DailyTrafficSummary telemetry={telemetry} now={now} stale={false} />,
  );
  expect(html).toContain('10 GB');
  expect(html).toContain('采样不完整');
  expect(html).not.toContain('今日数据不完整');
  expect(html).not.toContain('跨日边界按时间估算');
  expect(html).toContain('已更新');
});
it('retains stale values and clears them at the next day boundary', () => {
  expect(
    renderToStaticMarkup(<DailyTrafficSummary telemetry={telemetry} now={now} stale />),
  ).toContain('数据已过期');
  const html = renderToStaticMarkup(
    <DailyTrafficSummary telemetry={telemetry} now={Date.parse('2026-11-14T00:00:00Z')} stale />,
  );
  expect(html).not.toContain('等待今日采样');
  expect(html).not.toContain('10 GB');
  expect(html.match(/未知/g)).toHaveLength(3);
});

it('shows list upload and download regardless of billing mode, keeps stale values and clears yesterday', () => {
  const metrics = {
    received_at: '2026-11-13T12:00:00Z',
    expires_at: '2026-11-13T12:02:00Z',
    cpu: null,
    memory: null,
    daily_traffic: telemetry.daily_traffic,
    traffic_billing_mode: 'both' as const,
    quota_bytes: '5368709120',
  };
  const node = { state: 'online', metrics } as ListedNode;
  expect(nodeDailyTraffic(node, now)).toMatchObject({
    traffic: 10,
    trafficQuotaPercent: 200,
    trafficUploadLabel: '2 GB',
    trafficDownloadLabel: '8 GB',
  });
  const live = {
    ...node,
    metrics: {
      ...metrics,
      daily_traffic: { ...(telemetry.daily_traffic as DailyTraffic), tx_bytes: '0', quality: 0 },
      traffic_billing_mode: 'outbound' as const,
      traffic_expires_at: '2026-11-13T12:02:00Z',
    },
  };
  expect(nodeDailyTraffic(live, now)).toMatchObject({
    traffic: 8,
    trafficQuotaPercent: 0,
    trafficUploadLabel: '0 B',
    trafficDownloadLabel: '8 GB',
  });
  expect(nodeDailyTraffic({ ...node, state: 'offline' }, now)).toMatchObject({
    traffic: 10,
    trafficQuotaPercent: 200,
    trafficUploadLabel: '2 GB',
    trafficDownloadLabel: '8 GB',
  });
  expect(
    nodeDailyTraffic({ ...node, metrics: { ...live.metrics, quota_bytes: undefined } }, now)
      .trafficQuotaPercent,
  ).toBeNull();
  expect(nodeDailyTraffic(node, Date.parse('2026-11-14T00:00:00Z')).traffic).toBeNull();
});

it('recognizes unlimited traffic with a default or explicitly zero quota, even before sampling', () => {
  const node = { metrics: { quota_bytes: '0' } } as ListedNode;
  expect(nodeDailyTraffic(node, now)).toMatchObject({ trafficUnlimited: true, traffic: null });
  expect(nodeDailyTraffic({} as ListedNode, now).trafficUnlimited).toBe(false);
});

function renderPeriod(zone: string, current: string, sampled = current) {
  const filter = 'a'.repeat(64);
  return renderToStaticMarkup(
    <ToastStackProvider>
      <MemoryRouter>
        <TelemetryMonitoring
          now={Date.parse(current)}
          snapshot={{ received_at: sampled, stale: false, history: [] }}
          telemetry={{
            ...telemetry,
            settings: {
              revision: 2,
              connection_mode: 'auto_http_wss',
              collection_seconds: 30,
              http_report_seconds: 60,
              wss_report_seconds: 2,
              traffic: { ...defaultTrafficSettings, timezone: zone, reset_day: 30 },
            },
            daily_traffic: null,
            fast_received_at: sampled,
            fast: {
              sampled_at: sampled,
              sequence: '1',
              errors: [],
              elapsed_seconds: 1,
              interfaces: [],
              filter_revision: filter,
              traffic: {
                month_start: '2026-12-29T16:00:00Z',
                period_end: '2027-01-29T16:00:00Z',
                rx_bytes: '1048576',
                tx_bytes: '2097152',
                filter_revision: filter,
                quality: ['boundary_estimated'],
              },
            },
          }}
        />
      </MemoryRouter>
    </ToastStackProvider>,
  );
}

it('shows the reported ledger boundaries in the billing zone independently of browser time', () => {
  const current = '2027-01-01T06:00:00Z';
  const shanghai = renderPeriod('Asia/Shanghai', current);
  expect(shanghai).toContain('周期起点：2026/12/30 00:00:00');
  expect(shanghai).toContain('下次重置：2027/1/30 00:00:00');
  expect(shanghai).toContain('账期时区：Asia/Shanghai');
  expect(shanghai).toContain('剩余 29 天');
  expect(shanghai).toContain('已用 3 MB');
  expect(shanghai).toContain('周期边界存在未计入流量');
  // Older Agents can still report a transition period. Never rewrite its instants.
  const utc = renderPeriod('UTC', current);
  expect(utc).toContain('周期起点：2026/12/29 16:00:00');
  expect(utc).toContain('下次重置：2027/1/29 16:00:00');
});

it('stops treating a fresh sample as current at the exact reset instant', () => {
  const html = renderPeriod('Asia/Shanghai', '2027-01-29T16:00:00Z', '2027-01-29T15:59:59Z');
  expect(html).toContain('等待新周期采样');
  expect(html).toContain('周期起点：未知');
  expect(html).not.toContain('已用 3 MB');
  expect(html).not.toContain('已用 0 B');
});

it.each([
  { flags: ['partial'], label: '未报告异常' },
  { flags: ['partial', 'counter_reset'], label: '计数器已重置' },
])('ignores the legacy billing flag in $flags', ({ flags, label }) => {
  const at = new Date(now).toISOString();
  const html = renderToStaticMarkup(
    <ToastStackProvider>
      <MemoryRouter>
        <TelemetryMonitoring
          now={now}
          snapshot={{ received_at: at, stale: false, history: [] }}
          telemetry={{
            ...telemetry,
            // Exercise the legacy monthly flag independently of daily quality bits.
            daily_traffic: null,
            fast_received_at: at,
            fast: {
              sampled_at: at,
              sequence: '1',
              errors: [],
              elapsed_seconds: 1,
              interfaces: [],
              filter_revision: 'a'.repeat(64),
              traffic: { month_start: at, filter_revision: 'a'.repeat(64), quality: flags },
            },
          }}
        />
      </MemoryRouter>
    </ToastStackProvider>,
  );
  expect(html).toContain(label);
  expect(html).not.toMatch(/数据不完整|采样不完整|>partial</);
});
