import { ArrowRight, RefreshCw } from 'lucide-react';
import { memo, useMemo, useState } from 'react';
import {
  latestTCPProbe,
  type ProbeExtrema,
  type TCPRange,
  tcpHistoryBlocks,
  tcpHistorySlots,
  tcpHistorySummary,
  tcpRanges,
} from '@/api/tcp-probe-history';
import type { TelemetrySnapshot } from '@/api/telemetry';
import { Button } from '@/components/arc/button/button';
import { LineChart } from '@/components/arc/line-chart/line-chart';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import EmptyStates from '@/components/empty-states';
import InitialSkeleton from '@/components/initial-skeleton';
import {
  dateTimeFormat,
  metrics,
  rangeText,
  TCPProbeRow,
  timeFormat,
  valueText,
} from '@/components/tcp-probe-row';
import { useTCPProbeHistory } from './use-tcp-probe-history';
import { useTCPProbeSettings } from './use-tcp-probe-settings';

export default function TCPProbeQuality({
  id,
  active,
  telemetry,
  now,
  compact = false,
  controlledRange,
  hideRangeControl = false,
  refreshSignal,
  onDetails,
  onConfigure,
}: {
  id: string;
  active: boolean;
  telemetry?: TelemetrySnapshot;
  now: number;
  compact?: boolean;
  controlledRange?: TCPRange;
  hideRangeControl?: boolean;
  refreshSignal?: number;
  onDetails?: () => void;
  onConfigure?: () => void;
}) {
  const Heading = compact ? 'h2' : 'h3';
  const [view, setView] = useState<'blocks' | 'line'>('blocks');
  const probes = telemetry?.full?.tcp_probes;
  const {
    range: hookRange,
    setRange,
    result: historyResult,
    live,
    loading,
    refresh,
  } = useTCPProbeHistory(id, active, probes, controlledRange, refreshSignal);
  const range = controlledRange ?? hookRange;
  const displayedRange = compact ? '1h' : range;
  const result = historyResult?.range === displayedRange ? historyResult : undefined;
  const period = tcpRanges[displayedRange].period;
  const end = now || (result ? Date.parse(result.data.end) : 0);
  const start = end - tcpRanges[displayedRange].seconds * 1000;
  const points = useMemo(() => [...(result?.data.points ?? []), ...live], [result, live]);
  const blockHistory =
    compact && result
      ? {
          ...result.data,
          start: new Date(start).toISOString(),
          end: new Date(end).toISOString(),
          points: result.data.points.filter(
            (point) => Date.parse(point.sampled_at) >= start && Date.parse(point.sampled_at) < end,
          ),
        }
      : result?.data;
  const { settings, error, reload } = useTCPProbeSettings(id, active);
  const config = settings?.tcp_probe;
  const targets = config?.targets ?? [];

  return (
    <section className="v-card min-w-0 space-y-4" aria-label="线路质量">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-baseline gap-2">
          <Heading className="v-card-title">线路质量</Heading>
          <span className="text-(length:--text-xs) text-text-secondary tabular-nums">
            最近 {tcpRanges[displayedRange].label}
          </span>
        </div>
        {compact && onDetails && (
          <Button variant="ghost" size="sm" onClick={onDetails}>
            查看历史
            <ArrowRight size={14} aria-hidden="true" />
          </Button>
        )}
      </div>
      {!compact && (
        <div className="flex min-w-0 flex-wrap items-center justify-between gap-3">
          {!hideRangeControl ? (
            <SegmentedControl
              label="探测历史时间范围"
              className="max-w-full"
              value={range}
              onValueChange={(value) => setRange(value as TCPRange)}
              options={Object.entries(tcpRanges).map(([value, item]) => ({
                value,
                label: item.label,
              }))}
            />
          ) : (
            <span className="text-(length:--text-xs) text-text-secondary">
              当前跟随观测时间窗（最近 {tcpRanges[displayedRange].label}）
            </span>
          )}
          <div className="flex min-w-0 flex-wrap items-center gap-3">
            <SegmentedControl
              label="线路质量显示方式"
              value={view}
              onValueChange={(value) => setView(value as 'blocks' | 'line')}
              options={[
                { value: 'blocks', label: '色块' },
                { value: 'line', label: '折线图' },
              ]}
            />
            <Button
              loading={loading}
              variant="ghost"
              disabled={loading}
              onClick={() => {
                reload();
                refresh();
              }}
            >
              <RefreshCw size={16} aria-hidden="true" />
              刷新历史
            </Button>
          </div>
        </div>
      )}

      {!settings ? (
        error ? (
          <EmptyStates
            headingLevel={3}
            variant="unknown"
            title="延迟探测目标尚未读取"
            action={
              <Button variant="secondary" onClick={reload}>
                重新读取目标
              </Button>
            }
          />
        ) : (
          <InitialSkeleton label="正在读取 延迟探测目标" className="min-h-64" />
        )
      ) : !targets.length ? (
        <EmptyStates
          headingLevel={3}
          compact={compact}
          variant="unconfigured"
          title="尚未配置 延迟探测目标"
          action={
            onConfigure ? (
              <Button variant="secondary" size="sm" onClick={onConfigure}>
                配置探测目标
              </Button>
            ) : undefined
          }
        />
      ) : !compact && view === 'line' ? (
        <div className="min-w-0 space-y-4">
          <ProbeLineChart
            rows={targets.map((target, index) => ({
              key: target,
              name: config?.names?.[index] || target,
              slots: end > 0 ? tcpHistorySlots(points, target, start, end, period) : [],
            }))}
            period={period}
            loaded={!!result}
            loading={loading && !result && !live.length}
          />
        </div>
      ) : (
        <div className="min-w-0 space-y-2.5">
          <div
            aria-hidden="true"
            className="grid grid-cols-2 gap-x-4 text-(length:--text-xs) text-text-muted"
          >
            <span>线路与延迟</span>
            <span className="text-right">丢包率</span>
          </div>
          <ul className="space-y-4">
            {targets.map((target, index) => {
              const name = config?.names?.[index] || target;
              const probe = tcpHistorySummary(blockHistory, target);
              return (
                <TCPProbeRow
                  key={target}
                  name={name}
                  ping={latestTCPProbe(points, target)?.ping}
                  loss={probe?.loss}
                  slots={tcpHistoryBlocks(blockHistory, target, displayedRange, end)}
                  period={period}
                  loaded={!!result}
                />
              );
            })}
          </ul>
        </div>
      )}
    </section>
  );
}

export type ProbeChartRow = {
  key: string;
  name: string;
  slots: { start: number; point?: { ping: number; loss: number }; extrema?: ProbeExtrema }[];
};

export const ProbeLineChart = memo(
  function ProbeLineChart({
    rows,
    period,
    loaded,
    loading,
    metric = 'ping',
  }: {
    rows: ProbeChartRow[];
    period: number;
    loaded: boolean;
    loading: boolean;
    metric?: 'ping' | 'loss';
  }) {
    const format = period >= 3600 ? dateTimeFormat : timeFormat;
    const { label, unit } = metric === 'loss' ? metrics[1] : metrics[0];
    if (loading) return <InitialSkeleton label="正在读取 探测历史" className="min-h-60" />;
    if (!rows[0]?.slots.length) {
      return (
        <EmptyStates
          headingLevel={3}
          variant={loaded ? 'empty' : 'unknown'}
          title={loaded ? '暂无有效采样' : '历史尚未读取'}
        />
      );
    }
    return (
      <LineChart
        label={`线路 ${label}`}
        categoryLabel="时间段"
        height={240}
        curve="linear"
        legend
        emptyLabel={loaded ? '暂无有效采样' : '历史尚未读取'}
        data={(rows[0]?.slots ?? []).map(({ start }, index) => ({
          key: String(start),
          label: `${format.format(start * 1000)} - ${format.format((start + period) * 1000)}`,
          axisLabel: format.format(start * 1000),
          valueLabels: Object.fromEntries(
            rows.map(({ key, slots }) => {
              const { point, extrema } = slots[index] ?? {};
              return [
                key,
                [
                  point
                    ? `${valueText(point, 'ping')}${point.ping >= 0 ? ' ms' : ''}\n丢包率 ${point.loss}%`
                    : '无采样',
                  rangeText(extrema, 'ping'),
                  rangeText(extrema, 'loss'),
                ]
                  .filter(Boolean)
                  .join('\n'),
              ];
            }),
          ),
          values: Object.fromEntries(
            rows.map(({ key, slots }) => {
              const point = slots[index]?.point;
              if (!point) return [key, null];
              return [key, metric === 'loss' ? point.loss : point.ping >= 0 ? point.ping : null];
            }),
          ),
        }))}
        series={rows.map(({ key, name }, index) => ({
          key,
          label: name,
          color: `var(--series-${(index % 4) + 1})`,
          area: false,
        }))}
        formatValue={(value) => `${Number(value.toFixed(1))} ${unit}`}
        formatTick={(value) => `${Number(value.toFixed(1))} ${unit}`}
      />
    );
  },
  (previous, next) =>
    previous.metric === next.metric &&
    previous.period === next.period &&
    previous.loaded === next.loaded &&
    previous.loading === next.loading &&
    previous.rows.length === next.rows.length &&
    previous.rows.every((row, index) => {
      const other = next.rows[index];
      return (
        row.key === other.key &&
        row.name === other.name &&
        row.slots.length === other.slots.length &&
        row.slots.every(
          (slot, slotIndex) =>
            slot.start === other.slots[slotIndex].start &&
            slot.point?.ping === other.slots[slotIndex].point?.ping &&
            slot.point?.loss === other.slots[slotIndex].point?.loss &&
            slot.extrema?.min_ping === other.slots[slotIndex].extrema?.min_ping &&
            slot.extrema?.max_ping === other.slots[slotIndex].extrema?.max_ping &&
            slot.extrema?.max_loss === other.slots[slotIndex].extrema?.max_loss,
        )
      );
    }),
);
