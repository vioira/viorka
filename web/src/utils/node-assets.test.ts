import { afterEach, describe, expect, it, vi } from 'vitest';
import type { NodeRecord } from '@/api/nodes';
import {
  localDate,
  nodeCost,
  nodeExpiry,
  nodeExpiryCompact,
  nodeLastSeenCompact,
  nodeUptime,
} from './node-assets';

describe('node rental and host observations', () => {
  const time = '2026-11-20T03:04:00Z';
  const now = Date.parse(time);
  const host = { state: 'online', uptime_seconds: 1047600, uptime_sampled_at: time } as NodeRecord;
  it('keeps the measured duration through offline and stale states', () => {
    expect(nodeUptime(host, now + 600000)).toBe('12 天 3 小时');
    expect(nodeUptime(host, now + 900000)).toContain('上次采样');
    expect(nodeUptime({ ...host, state: 'offline' }, now)).toContain('上次采样');
    expect(nodeUptime({ ...host, uptime_seconds: undefined }, now)).toBe('暂无数据');
    expect(nodeUptime({ ...host, uptime_seconds: 0 }, now)).toBe('0 秒');
  });
  it('distinguishes unread billing from an unregistered price', () => {
    expect(nodeCost()).toBe('尚未读取');
    expect(nodeCost({ revision: 1 })).toBe('价格未登记');
    expect(nodeCost({ revision: 1, expires_at: time })).toBe('价格未登记');
  });
  it('shows zero prices as free regardless of currency or billing period', () => {
    expect(nodeCost({ revision: 1, price: '0', currency: 'USD', period_months: 1 })).toBe('免费');
    expect(nodeCost({ revision: 1, price: '0.00', currency: 'CNY', period_months: 12 })).toBe(
      '免费',
    );
    expect(nodeCost({ revision: 1, price: '0', currency: 'JPY', period_months: 60 })).toBe('免费');
  });
  it('keeps the original price and period for paid nodes', () => {
    expect(nodeCost({ revision: 1, price: '0.01', currency: 'EUR', period_months: 3 })).toBe(
      '0.01 EUR / 季',
    );
    expect(nodeCost({ revision: 2, price: '120', currency: 'CNY', period_months: 12 })).toBe(
      '120 CNY / 一年',
    );
    expect(nodeCost({ revision: 2, price: '240', currency: 'CNY', period_months: 24 })).toBe(
      '240 CNY / 两年',
    );
  });
  it('shows expiry and last seen independently of price', () => {
    expect(nodeExpiry(undefined, now)).toBe('尚未读取');
    expect(nodeExpiry({ revision: 1 }, now)).toBe('永不过期');
    expect(nodeExpiry({ revision: 1, expires_at: time }, now)).toContain('已到期');
    expect(nodeExpiryCompact({ revision: 1, expires_at: '2026-11-25T03:04:00Z' }, now)).toBe(
      '剩余 5 天',
    );
    expect(nodeExpiryCompact({ revision: 1, expires_at: '2026-11-18T03:04:00Z' }, now)).toBe(
      '已到期 2 天',
    );
    expect(nodeLastSeenCompact('2026-11-20T00:04:00Z', now)).toBe('3 小时前');
    expect(nodeLastSeenCompact('2026-11-18T03:04:00Z', now)).toBe('2 天前');
    expect(nodeLastSeenCompact('', now)).toBe('尚未上报');
  });
});

describe('local expiry date', () => {
  afterEach(() => vi.unstubAllEnvs());
  it('shows the calendar day in the browser zone across UTC midnight', () => {
    vi.stubEnv('TZ', 'America/New_York');
    expect(localDate(new Date('2026-11-02T04:59:59Z'))).toBe('2026-11-01');
  });
});
