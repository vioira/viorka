import type { DailyRange } from '@/api/daily-traffic';
import type {
  MemberTraffic,
  MemberTrafficItem,
  MemberTrafficQuery,
  TrafficKind,
  TrafficTimezone,
} from '@/api/member-traffic';
import type { LineChartDatum } from '@/components/arc/line-chart/line-chart';
import { dateFormatter } from '@/components/daily-traffic/days';
import { formatBytes } from '@/utils/byte-units';

export interface TrafficView {
  kind: TrafficKind;
  tz: TrafficTimezone;
  range: DailyRange;
  month?: string;
  hourDate?: string;
}

export function trafficQuery({
  kind,
  tz,
  range,
  month,
  hourDate,
}: TrafficView): MemberTrafficQuery {
  if (hourDate) return { kind, tz, granularity: 'hour', date: hourDate };
  return { kind, tz, granularity: 'day', range, month: range === 'month' ? month : undefined };
}

export function calendarOf(history: MemberTraffic, zone: TrafficTimezone) {
  const date = dateFormatter(zone);
  return {
    first: date.format(Date.parse(history.available_from)),
    last: date.format(Date.parse(history.server_time)),
  };
}

export function changeTimezone(
  view: TrafficView,
  tz: TrafficTimezone,
  history?: MemberTraffic,
): TrafficView {
  if (!history) return { ...view, tz };
  const { first, last } = calendarOf(history, tz);
  // A UTC date on either edge of the retained window may not exist in the new calendar.
  function clamp(value?: string) {
    if (!value) return value;
    const lower = first.slice(0, value.length);
    const upper = last.slice(0, value.length);
    return value < lower ? lower : value > upper ? upper : value;
  }
  return { ...view, tz, month: clamp(view.month), hourDate: clamp(view.hourDate) };
}

export function shiftDay(date: string, offset: number) {
  const value = new Date(date);
  value.setUTCDate(value.getUTCDate() + offset);
  return value.toISOString().slice(0, 10);
}

export function periodLabel(item: MemberTrafficItem, hourly: boolean) {
  const date = item.start.slice(0, 10);
  const time = hourly ? ` ${item.start.slice(11, 16)}` : '';
  const notes = [
    item.current && '统计中',
    item.total_bytes === null ? '无记录' : item.has_gap && '部分记录',
    item.has_estimate && '跨小时估算',
    item.delayed_bytes && item.delayed_bytes !== '0' && '含补记',
  ].filter(Boolean);
  return date + time + (notes.length ? `（${notes.join('，')}）` : '');
}

export function trafficPlot(history: MemberTraffic) {
  const hourly = history.granularity === 'hour';
  const values = history.items.map((item) =>
    item.total_bytes === null ? null : BigInt(item.total_bytes),
  );
  const max = values.reduce<bigint>((largest, n) => (n !== null && n > largest ? n : largest), 0n);
  // Only coordinates may lose precision. Table and tooltip labels use the original integers.
  let scale = 1n;
  while (max / scale > BigInt(Number.MAX_SAFE_INTEGER)) scale *= 1024n;
  const points: LineChartDatum[] = history.items.map((item, index) => {
    const n = values[index];
    return {
      key: item.start,
      label: periodLabel(item, hourly),
      axisLabel: hourly ? item.start.slice(11, 16) : item.start.slice(5, 10),
      values: { total: n === null ? null : Number(n / scale) + Number(n % scale) / Number(scale) },
      valueLabels: { total: formatBytes(item.total_bytes, '无记录') },
    };
  });
  return { points, formatTick: (n: number) => formatBytes(n * Number(scale)) };
}
