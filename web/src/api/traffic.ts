import { parseGbInput } from '@/utils/byte-units';
import type { Session } from './auth';
import { ApiError, apiRequest } from './client';
import { parseTask } from './tasks';

export type TrafficSettings = {
  interfaces: string;
  reset_day: number;
  reset_hour: number;
  reset_minute: number;
  timezone: string;
  billing_mode: 'both' | 'outbound' | 'inbound';
  quota_bytes: string;
};
export const defaultTrafficSettings: TrafficSettings = {
  interfaces: '',
  reset_day: 1,
  reset_hour: 0,
  reset_minute: 0,
  timezone: 'UTC',
  billing_mode: 'both',
  quota_bytes: '0',
};
export function isTrafficSettings(v: unknown): v is TrafficSettings {
  if (!v || typeof v !== 'object') return false;
  const s = v as TrafficSettings;
  if (
    typeof s.interfaces !== 'string' ||
    s.interfaces.length > 4159 ||
    !Number.isInteger(s.reset_day) ||
    s.reset_day < 1 ||
    s.reset_day > 31 ||
    !Number.isInteger(s.reset_hour) ||
    s.reset_hour < 0 ||
    s.reset_hour > 23 ||
    !Number.isInteger(s.reset_minute) ||
    s.reset_minute < 0 ||
    s.reset_minute > 59 ||
    !['both', 'outbound', 'inbound'].includes(s.billing_mode) ||
    typeof s.quota_bytes !== 'string' ||
    !/^(0|[1-9][0-9]{0,18})$/.test(s.quota_bytes) ||
    BigInt(s.quota_bytes) > 9223372036854775807n ||
    typeof s.timezone !== 'string' ||
    !s.timezone ||
    s.timezone === 'Local'
  )
    return false;
  const names = s.interfaces ? s.interfaces.split(',') : [];
  if (
    names.length > 64 ||
    new Set(names).size !== names.length ||
    names.some((n) => !/^[A-Za-z0-9_.:-]{1,64}$/.test(n))
  )
    return false;
  try {
    new Intl.DateTimeFormat('en', { timeZone: s.timezone });
    return true;
  } catch {
    return false;
  }
}
export function gbToBytes(value: string): string {
  return parseGbInput(value, 9223372036854775807n).toString();
}
export function billableTraffic(
  rx: string | undefined,
  tx: string | undefined,
  mode: TrafficSettings['billing_mode'],
): bigint | undefined {
  if (mode === 'inbound') return rx === undefined ? undefined : BigInt(rx);
  if (mode === 'outbound') return tx === undefined ? undefined : BigInt(tx);
  return rx === undefined || tx === undefined ? undefined : BigInt(rx) + BigInt(tx);
}
export async function calibrateTraffic(
  session: Session,
  id: string,
  key: string,
  period: string,
  rx: string,
  tx: string,
) {
  const task = parseTask(
    await apiRequest(`/nodes/${encodeURIComponent(id)}/traffic-calibrations`, {
      method: 'POST',
      csrfToken: session.csrf_token,
      json: {
        idempotency_key: key,
        calibration: { period_start: period, rx_bytes: rx, tx_bytes: tx },
      },
    }),
  );
  if (
    task.node_id !== id ||
    task.idempotency_key !== key ||
    task.operation !== 'traffic.calibrate'
  ) {
    throw new ApiError('流量校准任务与请求不匹配，请重新核对。', 'invalid-response');
  }
  return task;
}
