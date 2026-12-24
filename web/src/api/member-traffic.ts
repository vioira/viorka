import { ApiError, apiRequest } from './client';
import type { DailyRange } from './daily-traffic';

export type TrafficKind = 'subscription' | 'relay';
export type TrafficTimezone = 'UTC' | 'Asia/Shanghai';

export type MemberTrafficQuery = { kind: TrafficKind; tz: TrafficTimezone } & (
  | { granularity: 'day'; range: DailyRange; month?: string }
  | { granularity: 'hour'; date: string }
);

export interface TrafficAmounts {
  total_bytes: string | null;
  upload_bytes: string | null;
  download_bytes: string | null;
  undirected_bytes: string | null;
  estimated_bytes: string | null;
  delayed_bytes: string | null;
}

export interface MemberTrafficItem extends TrafficAmounts {
  start: string;
  end: string;
  current: boolean;
  has_gap: boolean;
  has_estimate: boolean;
  observed_hours: number;
  elapsed_hours: number;
}

export interface MemberTraffic extends TrafficAmounts {
  kind: TrafficKind;
  granularity: 'day' | 'hour';
  tz: TrafficTimezone;
  start: string;
  end: string;
  server_time: string;
  available_from: string;
  available_kinds: TrafficKind[];
  items: MemberTrafficItem[];
}

export type ReadMemberTraffic = (
  query: MemberTrafficQuery,
  signal: AbortSignal,
) => Promise<MemberTraffic>;

function validAmounts(value: TrafficAmounts) {
  const fields = [
    value.total_bytes,
    value.upload_bytes,
    value.download_bytes,
    value.undirected_bytes,
    value.estimated_bytes,
    value.delayed_bytes,
  ];
  if (value.total_bytes === null) return fields.every((v) => v === null);
  if (!fields.every((v): v is string => typeof v === 'string' && /^\d{1,22}$/.test(v)))
    return false;
  const [total, up, down, other, estimated, delayed] = fields.map(BigInt);
  return total === up + down + other && estimated + delayed <= total;
}

function validTime(value: unknown): value is string {
  return (
    typeof value === 'string' &&
    /^\d{4}-\d{2}-\d{2}T/.test(value) &&
    Number.isFinite(Date.parse(value))
  );
}

async function readTraffic(path: string, query: MemberTrafficQuery, signal: AbortSignal) {
  const result = await apiRequest<MemberTraffic>(path, { query, signal });
  if (
    result?.kind !== query.kind ||
    result.granularity !== query.granularity ||
    result.tz !== query.tz ||
    ![result.start, result.end, result.server_time, result.available_from].every(validTime) ||
    !Array.isArray(result.available_kinds) ||
    !result.available_kinds.includes('subscription') ||
    !validAmounts(result) ||
    !Array.isArray(result.items) ||
    result.items.length < 1 ||
    result.items.length > (query.granularity === 'day' ? 31 : 24) ||
    !result.items.every(
      (item) =>
        validTime(item?.start) &&
        validTime(item.end) &&
        validAmounts(item) &&
        typeof item.current === 'boolean' &&
        typeof item.has_gap === 'boolean' &&
        typeof item.has_estimate === 'boolean' &&
        Number.isInteger(item.observed_hours) &&
        Number.isInteger(item.elapsed_hours),
    )
  )
    throw new ApiError('流量历史数据格式异常，请刷新重试。', 'invalid-response');
  return result;
}

export const getMemberTraffic = (id: string, query: MemberTrafficQuery, signal: AbortSignal) =>
  readTraffic(`/members/${encodeURIComponent(id)}/traffic`, query, signal);

export const getPortalTraffic = (token: string, query: MemberTrafficQuery, signal: AbortSignal) =>
  readTraffic(`/subscription-links/${encodeURIComponent(token)}/portal/traffic`, query, signal);
