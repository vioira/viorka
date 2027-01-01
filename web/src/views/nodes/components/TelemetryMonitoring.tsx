import { CircleAlert, Hash, Network, Settings2, SlidersHorizontal } from 'lucide-react';
import { useState } from 'react';
import { useSearchParams } from 'react-router';
import type { MonitoringSnapshot } from '@/api/monitoring';
import {
  currentTraffic,
  type TelemetryInterface,
  type TelemetrySnapshot,
  telemetryStale,
  trafficPeriodEnd,
} from '@/api/telemetry';
import { billableTraffic, defaultTrafficSettings } from '@/api/traffic';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogContent, DialogTrigger } from '@/components/arc/dialog/dialog';
import { Switch } from '@/components/arc/switch/switch';
import { UsageMeter } from '@/components/arc/usage-meter/usage-meter';
import DataTable, { type DataColumn } from '@/components/data-table';
import {
  formatByteRate,
  formatBytes,
  formatQuotaBytes,
  quotaMeterAmount,
} from '@/utils/byte-units';
import { trafficQualityText } from '@/utils/traffic-quality';
import { trafficTime } from '@/utils/traffic-settings';
import DailyTrafficSummary from './DailyTrafficSummary';

function deviceColumns<T extends Record<string, unknown>>(
  columns: DataColumn<T>[],
): DataColumn<T>[] {
  return columns.map((column, index) => ({
    ...column,
    sortable: index === 0,
    render: (value, row) => (
      <span className="tabular-nums wrap-anywhere">
        {column.render ? column.render(value, row) : String(value ?? '未知')}
      </span>
    ),
  }));
}
export default function TelemetryMonitoring({
  snapshot,
  telemetry,
  now,
}: {
  snapshot: MonitoringSnapshot;
  telemetry: TelemetrySnapshot;
  now: number;
}) {
  const [exact, setExact] = useState(false);
  const [hideIdle, setHideIdle] = useState(false);
  const [params, setParams] = useSearchParams();
  function openSettings(target: string) {
    const next = new URLSearchParams(params);
    next.set('tab', 'settings');
    next.set('section', 'traffic');
    setParams(next);
    requestAnimationFrame(() =>
      document.getElementById(target)?.scrollIntoView({ block: 'start' }),
    );
  }
  const control = snapshot.telemetry_control;
  const staleFast = telemetryStale(telemetry, 'fast', now, control);
  const fast = staleFast ? undefined : telemetry.fast;
  const traffic = currentTraffic(fast, now);
  const billing = telemetry.settings?.traffic ?? defaultTrafficSettings;
  const used = telemetry.settings
    ? billableTraffic(traffic?.rx_bytes, traffic?.tx_bytes, billing.billing_mode)
    : undefined;
  const quota = BigInt(billing.quota_bytes);
  const quality = (values?: string[]) => trafficQualityText(values) || '未报告异常';
  const interfaces = fast?.errors.includes('network_unavailable') ? undefined : fast?.interfaces;
  const visibleInterfaces =
    interfaces?.filter(
      (i) =>
        !hideIdle ||
        i.rx_bytes_per_second !== 0 ||
        i.tx_bytes_per_second !== 0 ||
        i.quality.length > 0,
    ) ?? [];
  const meterSegments = [
    ...(billing.billing_mode !== 'outbound' && traffic?.rx_bytes !== undefined
      ? [{ id: 'rx', label: '接收（RX）', value: Number(traffic.rx_bytes) }]
      : []),
    ...(billing.billing_mode !== 'inbound' && traffic?.tx_bytes !== undefined
      ? [{ id: 'tx', label: '发送（TX）', value: Number(traffic.tx_bytes) }]
      : []),
  ];
  const trafficQuality = traffic?.quality.filter((q) => q !== 'partial') ?? [];
  const qualityStyle = trafficQuality.some((q) => ['counter_reset', 'persist_failed'].includes(q))
    ? 'bg-(--danger-muted) text-(--status-negative-text)'
    : trafficQuality.length
      ? 'bg-(--warning-muted) text-(--status-warning-text)'
      : 'bg-surface-muted text-text-secondary';
  const end = trafficPeriodEnd(traffic);
  const lastEnd = trafficPeriodEnd(fast?.traffic);
  const awaitingPeriod = lastEnd && now >= Date.parse(lastEnd);
  const remainingDays =
    telemetry.settings && end && now > 0
      ? Math.ceil((Date.parse(end) - now) / 86400000)
      : undefined;
  const boundary = (value?: string) =>
    value && telemetry.settings ? trafficTime(value, billing.timezone) : '未知';
  const counter = (value: string) =>
    exact ? `${BigInt(value).toLocaleString()} B` : formatBytes(value);
  return (
    <div className="space-y-4">
      <section className="v-card space-y-6 text-foreground" aria-label="节点流量">
        <DailyTrafficSummary telemetry={telemetry} now={now} stale={staleFast} />
        <div className="flex flex-wrap items-center justify-between gap-4">
          <div className="flex flex-wrap items-center gap-3">
            <h3 className="v-card-title">本周期流量</h3>
            <span className="text-(length:--text-xs) text-text-secondary">
              {telemetry.settings
                ? {
                    both: '双向计费（RX + TX）',
                    outbound: '仅上行（TX）',
                    inbound: '仅下行（RX）',
                  }[billing.billing_mode]
                : '计费设置未知'}
            </span>
            <Dialog>
              <DialogTrigger asChild>
                <Button variant="ghost">
                  <span
                    className={`inline-flex items-center gap-1 rounded border border-current px-2 py-1 text-(length:--text-xs) ${qualityStyle}`}
                  >
                    <CircleAlert size={14} aria-hidden="true" />
                    {!traffic
                      ? '数据未知'
                      : trafficQuality.length > 1
                        ? `${trafficQuality.length} 项采集异常`
                        : quality(trafficQuality)}
                  </span>
                </Button>
              </DialogTrigger>
              <DialogContent
                title="流量数据质量"
                description={traffic ? quality(trafficQuality) : '等待有效快速采样'}
              >
                <p className="text-text-secondary">
                  {trafficQuality.includes('boundary_estimated')
                    ? '重置时刻前后的流量无法准确拆分。请核对服务商账单，必要时校准本周期流量。'
                    : '累计值来自配置网卡的有效采样。采集间隔、计数器重置或过滤规则变化会影响统计完整性。'}
                </p>
              </DialogContent>
            </Dialog>
          </div>
          <div className="flex flex-wrap gap-2">
            <Button variant="secondary" onClick={() => openSettings('traffic-calibration')}>
              <SlidersHorizontal size={16} aria-hidden="true" />
              校准流量
            </Button>
            <Button variant="secondary" onClick={() => openSettings('traffic-settings')}>
              <Settings2 size={16} aria-hidden="true" />
              额度设置
            </Button>
          </div>
        </div>
        {used !== undefined ? (
          <UsageMeter
            label="当前计费用量"
            segments={meterSegments}
            limit={quota > 0n ? Number(quota) : undefined}
            formatAmount={quotaMeterAmount(quota)}
            freeLabel="剩余额度"
            overLabel="超出额度"
          />
        ) : (
          <div className="space-y-2 tabular-nums">
            <div className="flex flex-wrap items-baseline gap-3">
              <span className="text-(length:--text-xs) text-text-secondary">当前计费用量</span>
              <strong className="text-(length:--text-2xl) font-medium">未知</strong>
              <span className="text-text-secondary">
                {!telemetry.settings
                  ? '额度未知'
                  : quota === 0n
                    ? '无限额度'
                    : `/ ${formatQuotaBytes(quota)}`}
              </span>
            </div>
            <p className="text-(length:--text-xs) text-text-secondary">等待有效流量数据</p>
          </div>
        )}
        <div className="flex flex-wrap gap-x-6 gap-y-2 rounded-(--radius-control) border border-border bg-surface-muted p-3 text-(length:--text-xs) text-text-secondary tabular-nums">
          <span>周期起点：{boundary(traffic?.month_start)}</span>
          <span>下次重置：{boundary(end)}</span>
          {remainingDays !== undefined && <span>剩余 {remainingDays} 天</span>}
          {awaitingPeriod && <span>等待新周期采样</span>}
          <span className="wrap-anywhere">
            账期时区：{telemetry.settings ? billing.timezone : '未知'}
          </span>
        </div>
      </section>
      <section className="v-card space-y-4" aria-label="网卡流量">
        <div className="flex flex-wrap items-center justify-between gap-4">
          <div className="flex items-center gap-3">
            <h3 className="v-card-title">网卡流量</h3>
            <span className="text-(length:--text-xs) text-text-secondary">
              {interfaces ? `${visibleInterfaces.length} 个网卡` : '等待采样'}
            </span>
          </div>
          <div className="flex flex-wrap items-center gap-4">
            <label className="flex items-center gap-2 text-(length:--text-xs)">
              <Switch checked={hideIdle} onCheckedChange={setHideIdle} label="隐藏闲置网卡" />
            </label>
            <Button variant="ghost" aria-pressed={exact} onClick={() => setExact(!exact)}>
              <Hash size={16} aria-hidden="true" />
              {exact ? '显示易读单位' : '显示完整字节'}
            </Button>
          </div>
        </div>
        <DataTable
          loaded={interfaces !== undefined && interfaces !== null}
          emptyState={{
            variant: hideIdle ? 'no-results' : 'empty',
            action: hideIdle ? (
              <Button variant="secondary" onClick={() => setHideIdle(false)}>
                <Network size={16} aria-hidden="true" />
                显示闲置网卡
              </Button>
            ) : undefined,
          }}
          rows={visibleInterfaces}
          rowKey="name"
          caption="已过滤网卡的当前采样"
          emptyMessage={hideIdle ? '没有匹配的网卡' : '当前采样没有网卡'}
          unknownMessage="等待有效的网卡采样"
          columns={deviceColumns<TelemetryInterface>([
            { key: 'name', label: '网卡' },
            {
              key: 'rx_bytes_per_second',
              label: '接收速率',
              render: (_, i) => (
                <span style={{ color: 'var(--accent)' }}>
                  ↓ {formatByteRate(i.rx_bytes_per_second)}
                </span>
              ),
            },
            {
              key: 'tx_bytes_per_second',
              label: '发送速率',
              render: (_, i) => (
                <span style={{ color: 'var(--series-1)' }}>
                  ↑ {formatByteRate(i.tx_bytes_per_second)}
                </span>
              ),
            },
            { key: 'rx_bytes', label: '计数器接收', render: (_, i) => counter(i.rx_bytes) },
            { key: 'tx_bytes', label: '计数器发送', render: (_, i) => counter(i.tx_bytes) },
            {
              key: 'quality',
              label: '数据质量',
              mobileRole: 'status',
              render: (_, i) => (
                <span
                  className="rounded px-2 py-1 text-(length:--text-xs)"
                  style={{
                    color: i.quality.length ? 'var(--warning)' : 'var(--text-secondary)',
                    background: i.quality.length ? 'var(--warning-muted)' : 'var(--surface-muted)',
                  }}
                >
                  {quality(i.quality)}
                </span>
              ),
            },
          ])}
        />
      </section>
    </div>
  );
}
