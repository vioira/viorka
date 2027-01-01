import { isTimeZone } from '@/utils/time-zone';
import { ApiError, apiRequest } from './client';
import { type DailyTrafficRecord, isDailyTrafficRecord } from './telemetry';
import type { TrafficSettings } from './traffic';

export type DailyRange = '7d' | '30d' | 'month';
export type TrafficCalendar = {
  start: string;
  end: string;
  today: string;
  earliest: string;
  timezone: string;
  billing_mode: TrafficSettings['billing_mode'];
};
export type DailyTrafficHistory = {
  calendar: TrafficCalendar;
  items: DailyTrafficRecord[];
};

function validDate(value: unknown): value is string {
  return (
    typeof value === 'string' &&
    /^\d{4}-\d{2}-\d{2}$/.test(value) &&
    Number.isFinite(Date.parse(value)) &&
    new Date(value).toISOString().slice(0, 10) === value
  );
}

function validHistory(history: DailyTrafficHistory) {
  const c = history?.calendar;
  return (
    c &&
    [c.earliest, c.start, c.end, c.today].every(validDate) &&
    c.earliest <= c.start &&
    c.start <= c.end &&
    c.end <= c.today &&
    Date.parse(c.end) - Date.parse(c.start) <= 30 * 86400000 &&
    typeof c.timezone === 'string' &&
    isTimeZone(c.timezone) &&
    ['both', 'inbound', 'outbound'].includes(c.billing_mode) &&
    Array.isArray(history.items) &&
    history.items.length <= 1024 &&
    history.items.every(isDailyTrafficRecord)
  );
}

export async function readDailyTraffic(
  nodeId: string,
  scope: 'console' | 'public',
  range: DailyRange,
  month: string | undefined,
  signal: AbortSignal,
) {
  const anonymous = scope === 'public';
  const history = await apiRequest<DailyTrafficHistory>(
    `${anonymous ? '/status' : ''}/nodes/${encodeURIComponent(nodeId)}/traffic/daily`,
    {
      signal,
      credentials: anonymous ? 'omit' : 'same-origin',
      query: { range, month: range === 'month' ? month : undefined },
    },
  );
  if (!validHistory(history)) {
    throw new ApiError('每日流量数据格式异常，请刷新后重试。', 'invalid-response');
  }
  return history;
}
