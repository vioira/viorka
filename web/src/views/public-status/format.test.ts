import { describe, expect, it } from 'vitest';
import type { StatusNode } from '@/api/public-status';
import { formatRegionCode } from '@/utils/ip-region';
import { periodPriceCNY, periodUsage, rentalValue, statusRegion } from './format';

const asset = {
  price: '60',
  months: 1,
  expires: '2026-03-31T00:00:00Z',
  currency: 'EUR',
} as StatusNode;
const rates = {
  day: '2026-03-01',
  quotes: { CNY: { date: '2026-03-01', rate: 7 }, EUR: { date: '2026-03-01', rate: 0.875 } },
};
describe('公开指标口径', () => {
  it('按自然月起止折算剩余租金并换算交叉汇率', () => {
    const middle = (Date.parse(asset.expires ?? '') + Date.parse('2026-02-28T00:00:00Z')) / 2;
    expect(rentalValue(asset, rates, middle)).toBe(240);
    expect(rentalValue(asset, { day: '', quotes: null }, middle)).toBeNull();
    expect(rentalValue({ ...asset, price: '0', expires: null }, rates, middle)).toBe(0);
  });
  it('免费节点估值为零，付费节点缺少到期日或汇率时保留未知状态', () => {
    const missingRates = { day: '', quotes: null };
    const free = { ...asset, price: null, currency: '', months: null, expires: null };
    expect(periodPriceCNY(free, missingRates)).toBe(0);
    expect(rentalValue(free, missingRates, 0)).toBe(0);
    expect(rentalValue({ ...asset, expires: null }, rates, 0)).toBeNull();
    expect(rentalValue(asset, missingRates, 0)).toBeNull();
    expect(rentalValue(asset, missingRates, Date.parse(asset.expires ?? ''))).toBe(0);
  });
  it.each([
    ['TW', 'CNTW', '台北', '中国台湾 台北'],
    ['HK', 'CNHK', '香港', '中国香港'],
    ['MO', 'CNMO', '澳门', '中国澳门'],
    ['CN', 'CN', '广州', '中国广州'],
    ['JP', 'JP', '东京', '日本东京'],
  ])('公开地区 %s 的显示代码与地名', (country, code, city, name) => {
    expect(formatRegionCode(country)).toBe(code);
    expect(statusRegion({ country, city })).toBe(name);
  });
  it('月账期流量保留精度与未知状态', () => {
    const f = {
      period_end: '2027-01-01T00:00:00Z',
      period_rx: '10',
      period_tx: '9007199254740993',
      billing_mode: 'outbound',
    } as NonNullable<StatusNode['fast']>;
    expect(periodUsage(f, 0)).toBe(9007199254740993n);
    expect(periodUsage({ ...f, billing_mode: 'both' }, 0)).toBe(9007199254741003n);
    expect(periodUsage({ ...f, period_tx: null }, 0)).toBeNull();
    expect(periodUsage({ ...f, period_rx: null, traffic_quality: ['identity_changed'] }, 0)).toBe(
      9007199254740993n,
    );
    expect(periodUsage({ ...f, billing_mode: 'inbound', period_tx: null }, 0)).toBe(10n);
    expect(periodUsage({ ...f, billing_mode: 'both', period_tx: null }, 0)).toBeNull();
    expect(periodUsage({ ...f, period_start: '2026-12-01T00:00:00Z' }, 0)).toBeNull();
    expect(periodUsage({ ...f, period_end: 'invalid' }, 0)).toBeNull();
    expect(periodUsage(f, Date.parse(f.period_end ?? ''))).toBeNull();
  });
});
