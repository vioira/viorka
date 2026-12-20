import type { DailyTrafficHistory } from '@/api/daily-traffic';
import { type DailyTrafficRecord, isDailyTrafficRecord } from '@/api/telemetry';
import type { LineChartDatum } from '@/components/arc/line-chart/line-chart';
import { formatBytes } from '@/utils/byte-units';

export function dateFormatter(timeZone: string) {
  return new Intl.DateTimeFormat('sv-SE', {
    timeZone,
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
  });
}

export function shiftMonth(month: string, offset: number) {
  const first = new Date(`${month}-01T00:00:00Z`);
  first.setUTCMonth(first.getUTCMonth() + offset);
  return first.toISOString().slice(0, 7);
}

export function qualityNotes(quality: number) {
  return [
    quality & 1 ? '采样不完整' : '',
    quality & 2 ? '跨日边界按时间估算' : '',
    quality & 4 ? '统计网卡已变化' : '',
    quality & 8 ? '历史补报存在缺口' : '',
  ].filter(Boolean);
}

export type TrafficDay = {
  date: string;
  records: DailyTrafficRecord[];
  notes: string[];
  rx: bigint | null;
  tx: bigint | null;
  total: bigint | null;
};

// Merge the live snapshot only into today's cumulative interval. Never add a
// snapshot to the counters already saved for that interval.
function currentRecords(
  history: DailyTrafficHistory,
  live: DailyTrafficRecord | null | undefined,
  format: Intl.DateTimeFormat,
) {
  const { items, calendar } = history;
  if (
    calendar.end !== calendar.today ||
    !isDailyTrafficRecord(live) ||
    format.format(Date.parse(live.day_start)) !== calendar.today
  )
    return items;
  const start = Date.parse(live.day_start);
  const end = Date.parse(live.day_end);
  const existing = items.find((item) => Date.parse(item.day_start) === start);
  if (existing) {
    if (
      Date.parse(existing.day_end) !== end ||
      Date.parse(existing.sampled_at) >= Date.parse(live.sampled_at)
    )
      return items;
    return items.map((item) => (item === existing ? live : item));
  }
  if (items.some((item) => Date.parse(item.day_start) < end && Date.parse(item.day_end) > start))
    return items;
  return [...items, live];
}

export function trafficDays(
  history: DailyTrafficHistory,
  live: DailyTrafficRecord | null | undefined,
  now: number,
) {
  const { calendar } = history;
  const format = dateFormatter(calendar.timezone);
  const byDate = new Map<string, DailyTrafficRecord[]>();
  for (const item of currentRecords(history, live, format)) {
    const date = format.format(Date.parse(item.day_start));
    const rows = byDate.get(date) ?? [];
    rows.push(item);
    byDate.set(date, rows);
  }
  const days: TrafficDay[] = [];
  let rx = 0n;
  let tx = 0n;
  let known = 0;
  let flagged = 0;
  // These UTC dates enumerate labels only. The ledger supplies the actual
  // boundaries, including short and long days across timezone transitions.
  const cursor = new Date(calendar.start);
  while (cursor.getTime() <= Date.parse(calendar.end)) {
    const date = cursor.toISOString().slice(0, 10);
    cursor.setUTCDate(cursor.getUTCDate() + 1);
    const records = byDate.get(date) ?? [];
    if (!records.length) {
      days.push({ date, records, notes: [], rx: null, tx: null, total: null });
      continue;
    }
    const down = records.reduce((sum, item) => sum + BigInt(item.rx_bytes), 0n);
    const up = records.reduce((sum, item) => sum + BigInt(item.tx_bytes), 0n);
    const notes = qualityNotes(records.reduce((mask, item) => mask | item.quality, 0));
    if (
      records.some(
        (row) =>
          Date.parse(row.day_end) <= now && Date.parse(row.sampled_at) < Date.parse(row.day_end),
      )
    ) {
      notes.push('未采样至日末');
    }
    if (
      records.some(
        (row) => Date.parse(row.day_end) > now && now - Date.parse(row.sampled_at) > 300_000,
      )
    ) {
      notes.push('采样已过期');
    }
    if (records.length > 1) notes.push(`按起始日期合并 ${records.length} 段记录`);
    if (notes.length) flagged++;
    days.push({ date, records, notes, rx: down, tx: up, total: down + up });
    rx += down;
    tx += up;
    known++;
  }
  return {
    days,
    known,
    flagged,
    rx: known ? rx : null,
    tx: known ? tx : null,
    total: known ? rx + tx : null,
  };
}

export function trafficPoints(days: TrafficDay[]): LineChartDatum[] {
  return days.map((day) => ({
    key: day.date,
    label: day.date + (day.total === null ? '（缺报）' : day.notes.length ? '（有标记）' : ''),
    axisLabel: day.date.slice(5),
    values: {
      rx: day.rx === null ? null : Number(day.rx),
      tx: day.tx === null ? null : Number(day.tx),
    },
    valueLabels: { rx: formatBytes(day.rx, '缺报'), tx: formatBytes(day.tx, '缺报') },
  }));
}
