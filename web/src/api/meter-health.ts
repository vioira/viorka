import { ApiError, apiRequest } from './client';
import { decimalCounter } from './telemetry';

const meterStates = ['normal', 'waiting', 'expiring', 'expired', 'error'] as const;
const meterReasons = [
  'restore_pending',
  'grant_failed',
  'meter_disabled',
  'counter_gap',
  'invalid_sample',
  'period_changed',
  'permission_denied',
  'unsupported',
  'table_error',
] as const;

export type MeterHealthItem = {
  user_id: string;
  username: string;
  engine_id: string;
  engine: string;
  service_id: string;
  kind: 'subscription' | 'relay';
  required: boolean;
  state: (typeof meterStates)[number];
  reason?: (typeof meterReasons)[number];
  sampled_at?: string;
  expires_at?: string;
  used_bytes: string;
};

export type MeterHealthPage = {
  checked_at: string;
  next_change_at?: string;
  expiring: number;
  expired: number;
  affected_users: number;
  affected_lines: number;
  total: number;
  items: MeterHealthItem[];
};

const timestamp = (value: unknown) =>
  typeof value === 'string' && Number.isFinite(Date.parse(value));
const validItem = (item: MeterHealthItem) =>
  item &&
  [item.user_id, item.username, item.engine_id, item.engine, item.service_id].every(
    (value) => typeof value === 'string' && value.length > 0,
  ) &&
  ['subscription', 'relay'].includes(item.kind) &&
  typeof item.required === 'boolean' &&
  meterStates.includes(item.state) &&
  (item.reason === undefined || meterReasons.includes(item.reason)) &&
  decimalCounter(item.used_bytes) &&
  (item.state === 'waiting' || item.state === 'error' || timestamp(item.sampled_at)) &&
  (item.state !== 'error' || item.reason !== undefined) &&
  ((item.sampled_at === undefined && item.expires_at === undefined) ||
    (timestamp(item.sampled_at) && timestamp(item.expires_at)));

export function parseMeterHealth(page: MeterHealthPage): MeterHealthPage {
  if (
    !page ||
    !timestamp(page.checked_at) ||
    (page.next_change_at !== undefined && !timestamp(page.next_change_at)) ||
    ![page.expiring, page.expired, page.affected_users, page.affected_lines, page.total].every(
      (n) => Number.isSafeInteger(n) && n >= 0,
    ) ||
    page.expiring + page.expired > page.total ||
    page.affected_users > page.total ||
    !Array.isArray(page.items) ||
    page.items.length > page.total ||
    !page.items.every(validItem)
  ) {
    throw new ApiError('计量状态响应无效，请重新检查。', 'invalid-response');
  }
  return page;
}

export async function getMeterHealth(
  nodeID: string,
  pageIndex: number,
  pageSize: number,
  signal: AbortSignal,
) {
  return parseMeterHealth(
    await apiRequest<MeterHealthPage>(`/nodes/${encodeURIComponent(nodeID)}/meter-health`, {
      query: { pageIndex, pageSize },
      signal,
    }),
  );
}
