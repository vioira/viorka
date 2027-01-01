import {
  defaultTrafficSettings,
  gbToBytes,
  isTrafficSettings,
  type TrafficSettings,
} from '@/api/traffic';
import { quotaGbInput } from '@/utils/byte-units';
import { invalidTimeZoneMessage, isTimeZone } from '@/utils/time-zone';

export function trafficTime(value: string, timeZone = defaultTrafficSettings.timezone) {
  return new Date(value).toLocaleString('zh-CN', { timeZone, hourCycle: 'h23' });
}

export type TrafficValues = {
  interfaces: string;
  day: string;
  time: string;
  timezone: string;
  quota: string;
  billing: TrafficSettings['billing_mode'];
};

export function trafficQuotaBytes(value: string, savedBytes?: string) {
  return savedBytes !== undefined && value === quotaGbInput(savedBytes)
    ? savedBytes
    : gbToBytes(value);
}

export function trafficValues(settings = defaultTrafficSettings): TrafficValues {
  return {
    interfaces: settings.interfaces,
    day: String(settings.reset_day),
    time: `${String(settings.reset_hour).padStart(2, '0')}:${String(settings.reset_minute).padStart(2, '0')}`,
    timezone: settings.timezone,
    quota: quotaGbInput(settings.quota_bytes),
    billing: settings.billing_mode,
  };
}

export class TrafficCycleError extends Error {}

export function trafficSettings(
  values: TrafficValues,
  previous?: TrafficSettings,
): TrafficSettings {
  const [hour, minute] = values.time.split(':').map(Number);
  const next: TrafficSettings = {
    interfaces: [
      ...new Set(
        values.interfaces
          .split(',')
          .map((n) => n.trim())
          .filter(Boolean),
      ),
    ]
      .sort()
      .join(','),
    reset_day: Number(values.day),
    reset_hour: hour,
    reset_minute: minute,
    timezone: values.timezone.trim(),
    billing_mode: values.billing,
    quota_bytes: trafficQuotaBytes(values.quota, previous?.quota_bytes),
  };
  if (!/^\d+$/.test(values.day) || !/^\d{2}:\d{2}$/.test(values.time) || !isTrafficSettings(next)) {
    if (!isTimeZone(next.timezone)) throw new TrafficCycleError(invalidTimeZoneMessage);
    throw new TrafficCycleError('请核对网卡名称、每月 1 到 31 日的重置日期和时间。');
  }
  return next;
}
