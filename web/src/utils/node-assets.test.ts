import { afterEach, describe, expect, it, vi } from 'vitest';
import type { NodeRecord } from '@/api/nodes';
import {
  localDate,
  nodeCost,
  nodeExpiry,
  nodeExpiryCompact,
  nodeLastSeenCompact,
  nodeUptime,
  rentalPrice,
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
  it('treats an unset price as free only after reading billing', () => {
    expect(nodeCost()).toBe('尚未读取');
    expect(nodeCost({ revision: 1 })).toBe('免费');
    expect(nodeCost({ revision: 1, expires_at: time })).toBe('免费');
  });
  it('shows zero prices as free regardless of currency or billing period', () => {
    expect(nodeCost({ revision: 1, price: '0', currency: 'USD', period_months: 1 })).toBe('免费');
    expect(nodeCost({ revision: 1, price: '0.00', currency: 'CNY', period_months: 12 })).toBe(
      '免费',
    );
    expect(nodeCost({ revision: 1, price: '0', currency: 'JPY', period_months: 60 })).toBe('免费');
  });
  it.each([
    ['29.00', 'CNY', 1, '¥29 / 月'],
    ['40', 'CNY', 3, '¥40 / 季'],
    ['0.01', 'EUR', 6, '€0.01 / 半年'],
    ['120', 'USD', 12, '$120 / 年'],
    ['240.50', 'USD', 24, '$240.5 / 两年'],
    ['700', 'JPY', 36, 'JP¥700 / 三年'],
    ['29.01', 'CNY', 48, '¥29.01 / 四年'],
    ['9007199254740993.99', 'EUR', 60, '€9007199254740993.99 / 五年'],
  ] as const)('formats %s %s for a %i-month term', (price, currency, months, expected) => {
    expect(nodeCost({ revision: 1, price, currency, period_months: months })).toBe(expected);
  });
  it('rounds converted prices without inventing a missing period', () => {
    expect(rentalPrice({ price: 15.987, currency: 'CNY', months: 12 })).toBe('¥15.99 / 年');
    expect(rentalPrice({ price: '29', currency: 'CNY', months: null })).toBe('¥29');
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
