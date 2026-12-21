import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { nodeTime } from '@/api/nodes';
import type { ProbeExtrema } from '@/api/tcp-probe-history';
import type { TCPProbe } from '@/api/telemetry';
import { Button } from '@/components/arc/button/button';
import { Tooltip } from '@/components/arc/tooltip/tooltip';

type Metric = 'ping' | 'loss';
export const timeFormat = new Intl.DateTimeFormat('zh-CN', {
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});
export const dateTimeFormat = new Intl.DateTimeFormat('zh-CN', {
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});
export const metrics = [
  { key: 'ping', label: '延迟', unit: 'ms' },
  { key: 'loss', label: '丢包率', unit: '%' },
] as const;
function tone(value: number | undefined, metric: Metric) {
  if (value === undefined) return 'unknown';
  if (metric === 'ping') {
    if (value === -1 || value >= 300) return 'critical';
    if (value >= 200) return 'elevated';
    if (value >= 100) return 'moderate';
    return value > 50 ? 'good' : 'excellent';
  }
  if (value >= 50) return 'critical';
  if (value >= 33) return 'elevated';
  if (value >= 20) return 'moderate';
  if (value >= 10) return 'good';
  return 'excellent';
}
const readingTone = {
  excellent: 'text-(--status-positive-text)',
  good: 'text-(--status-positive-text)',
  moderate: 'text-(--status-warning-text)',
  elevated: 'text-(--status-warning-text)',
  critical: 'text-(--status-negative-text)',
  unknown: 'text-text-secondary',
} as const;

export function valueText(probe: Pick<TCPProbe, Metric>, metric: Metric) {
  return metricText(probe[metric], metric);
}
function metricText(value: number, metric: Metric) {
  if (metric === 'ping' && value === -1) return '--';
  return metric === 'loss' ? String(Number(value.toFixed(1))) : value.toFixed(1);
}

export function rangeText(extrema: ProbeExtrema | undefined, metric: Metric) {
  if (!extrema) return '';
  if (metric === 'loss') return `最高丢包率 ${metricText(extrema.max_loss, 'loss')}%`;
  if (extrema.min_ping === undefined || extrema.max_ping === undefined) return '';
  return `延迟范围 ${metricText(extrema.min_ping, 'ping')} 至 ${metricText(extrema.max_ping, 'ping')} ms`;
}

type ProbeSlot = {
  start: number;
  end: number;
  point?: Pick<TCPProbe, Metric>;
  extrema?: ProbeExtrema;
};
export const TCPProbeRow = memo(function TCPProbeRow({
  name,
  ping,
  loss,
  slots,
  period,
  loaded,
}: {
  name: string;
  ping?: number;
  loss?: number;
  slots: ProbeSlot[];
  period: number;
  loaded: boolean;
}) {
  return (
    <li className="grid min-w-0 grid-cols-2 gap-x-4">
      {metrics.map(({ key, label, unit }) => {
        const value = key === 'ping' ? ping : loss;
        const color = tone(value, key);
        return (
          <div key={key} className="min-w-0">
            <div className="flex min-h-7 in-[.status-node-card]:min-h-5 flex-wrap items-baseline justify-between gap-x-2">
              {key === 'ping' ? (
                <span className="min-w-0 text-(length:--text-sm) font-medium wrap-anywhere">
                  {name}
                </span>
              ) : (
                <span className="sr-only">{label}</span>
              )}
              <span
                className={`ml-auto shrink-0 text-(length:--text-sm) font-medium tabular-nums ${readingTone[color]}`}
              >
                {value === undefined ? '未知' : metricText(value, key)}
                {value !== undefined && value >= 0 && (
                  <span className="ml-1 text-(length:--text-xs) font-normal text-text-secondary">
                    {unit}
                  </span>
                )}
              </span>
            </div>
            {slots.length ? (
              <Timeline
                slots={slots}
                name={name}
                metric={key}
                label={label}
                unit={unit}
                period={period}
                loaded={loaded}
              />
            ) : (
              <div className="h-(--control-height-md)" />
            )}
          </div>
        );
      })}
    </li>
  );
});
// One interactive trigger per timeline; the individual samples are lightweight chart marks.
const TimelineMarks = memo(function TimelineMarks({
  colors,
  selected,
}: {
  colors: string;
  selected?: number;
}) {
  return (
    <div
      className="pointer-events-none absolute inset-x-0 top-1/2 flex h-4 in-[.status-node-card]:h-2.5 in-[.status-node-card]:gap-0.5 -translate-y-1/2 gap-1"
      aria-hidden="true"
    >
      {colors.split(',').map((entry, index) => {
        const [bucket, color] = entry.split(':');
        return (
          <span
            key={bucket}
            data-selected={selected === index || undefined}
            className="min-w-0 flex-1 group-data-[tcp-active=true]/tcp-timeline:[&:not([data-selected=true])]:opacity-(--probe-inactive-opacity) data-[selected=true]:relative data-[selected=true]:z-10 data-[selected=true]:scale-110 pointer-coarse:motion-safe:data-[selected=true]:scale-y-150 motion-reduce:data-[selected=true]:scale-100"
            style={{ background: `var(--probe-${color})` }}
          />
        );
      })}
    </div>
  );
});

function Timeline({
  slots,
  name,
  metric,
  label,
  unit,
  period,
  loaded,
}: {
  slots: ProbeSlot[];
  name: string;
  metric: Metric;
  label: string;
  unit: string;
  period: number;
  loaded: boolean;
}) {
  const [selected, setSelected] = useState<number>();
  const [width, setWidth] = useState(0);
  const [pointer, setPointer] = useState<'hover' | 'touch'>();
  const [open, setOpen] = useState(false);
  const touchId = useRef<number | null>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const rectRef = useRef<{ left: number; width: number } | null>(null);
  const measure = useCallback((trigger: HTMLButtonElement) => {
    const rect = trigger.getBoundingClientRect();
    rectRef.current = rect;
    setWidth(rect.width);
    return rect;
  }, []);
  useEffect(() => {
    const trigger = triggerRef.current;
    if (!open || !trigger) return;
    const observer = new ResizeObserver(() => measure(trigger));
    observer.observe(trigger);
    return () => observer.disconnect();
  }, [open, measure]);
  const active = pointer === 'hover' || open;
  const displayed = slots;
  const colors = useMemo(
    () =>
      displayed.map(({ start, point }) => `${start}:${tone(point?.[metric], metric)}`).join(','),
    [displayed, metric],
  );
  const selectedIndex = displayed.findIndex((slot) => slot.start === selected);
  const index = selectedIndex < 0 ? displayed.length - 1 : selectedIndex;
  const slot = displayed[index];
  const { start: bucket, point } = slot;
  const range = rangeText(slot.extrema, metric);
  const bucketLabel = `${nodeTime(new Date(bucket * 1000).toISOString())} 至 ${nodeTime(new Date(slot.end * 1000).toISOString())}`;
  const format = period >= 3600 ? dateTimeFormat : timeFormat;
  const timeLabel = `${format.format(bucket * 1000)} - ${format.format(slot.end * 1000)}`;
  const selectAt = (event: React.PointerEvent<HTMLButtonElement>, refreshRect: boolean) => {
    if (event.pointerType === 'touch' && event.pointerId !== touchId.current) return;
    const rect =
      refreshRect || !rectRef.current?.width ? measure(event.currentTarget) : rectRef.current;
    if (!rect.width) return;
    setPointer(event.pointerType === 'touch' ? 'touch' : 'hover');
    const nextStart =
      displayed[
        Math.max(
          0,
          Math.min(
            displayed.length - 1,
            Math.floor(((event.clientX - rect.left) / rect.width) * displayed.length),
          ),
        )
      ].start;
    setSelected((prev) => (prev === nextStart ? prev : nextStart));
  };
  const cancelTouch = (event: React.PointerEvent<HTMLButtonElement>) => {
    if (event.pointerId !== touchId.current) return;
    touchId.current = null;
    setOpen(false);
  };
  return (
    <div
      className="group/tcp-timeline relative min-w-0"
      data-tcp-timeline
      data-tcp-active={active || undefined}
    >
      <Tooltip
        open={open}
        onOpenChange={(next) => {
          // Radix requests dismissal on a second press of the same trigger.
          if (touchId.current === null) setOpen(next);
        }}
        sideOffset={pointer === 'touch' ? 32 : undefined}
        contentClassName={pointer === 'touch' ? 'pointer-events-none' : undefined}
        anchorOffset={((width + 4) * (index + 0.5)) / displayed.length - 2}
        content={
          <div className="flex flex-wrap items-baseline gap-x-3 tabular-nums">
            <span>{timeLabel}</span>
            <span>
              {point
                ? `${valueText(point, metric)}${point[metric] >= 0 ? ` ${unit}` : ''}`
                : loaded
                  ? '无探测数据'
                  : '历史尚未读取'}
            </span>
            {range && <span>{range}</span>}
          </div>
        }
      >
        <Button
          ref={triggerRef}
          type="button"
          variant="ghost"
          className="w-full min-w-0 touch-pan-y touch-pinch-zoom select-none bg-transparent! in-[.status-node-card]:h-4! in-[.status-node-card]:min-h-4! max-sm:in-[.status-node-card]:min-h-10! pointer-coarse:in-[.status-node-card]:min-h-10! in-[.status-node-card]:p-0!"
          onFocus={(event) => {
            measure(event.currentTarget);
            if (event.currentTarget.matches(':focus-visible')) {
              setPointer(undefined);
              setOpen(true);
            }
          }}
          onPointerEnter={(event) => selectAt(event, true)}
          onPointerLeave={(event) => {
            if (event.pointerType !== 'touch') setPointer(undefined);
          }}
          onPointerMove={(event) => selectAt(event, false)}
          onPointerDown={(event) => {
            if (event.pointerType === 'touch') {
              if (!event.isPrimary) return;
              touchId.current = event.pointerId;
              event.currentTarget.setPointerCapture(event.pointerId);
              setOpen(true);
            }
            selectAt(event, true);
          }}
          onPointerUp={(event) => {
            if (event.pointerId !== touchId.current) return;
            selectAt(event, false);
            touchId.current = null;
          }}
          onPointerCancel={cancelTouch}
          onLostPointerCapture={cancelTouch}
          onClick={(event) => {
            // A tap can also synthesize a click after pointerup. Keep its reading pinned.
            event.preventDefault();
            setOpen(event.detail > 0 || !open);
          }}
          onKeyDown={(event) => {
            if (event.key === 'Escape') {
              setPointer(undefined);
              setOpen(false);
            }
            if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
            setOpen(true);
            event.preventDefault();
            setSelected(
              displayed[
                event.key === 'Home'
                  ? 0
                  : event.key === 'End'
                    ? displayed.length - 1
                    : Math.max(
                        0,
                        Math.min(
                          displayed.length - 1,
                          index + (event.key === 'ArrowRight' ? 1 : -1),
                        ),
                      )
              ].start,
            );
          }}
          aria-label={`${name}，${bucketLabel}，${label} ${point ? valueText(point, metric) : '无数据'}${point && point[metric] >= 0 ? unit : ''}${range ? `，${range}` : ''}，左右方向键查看时间格`}
        />
      </Tooltip>
      <TimelineMarks selected={active ? index : undefined} colors={colors} />
    </div>
  );
}
