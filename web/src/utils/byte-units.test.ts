import { expect, it } from 'vitest';
import {
  byteAmount,
  bytesToGbInput,
  formatByteRate,
  formatBytes,
  formatQuotaBytes,
  GB,
  MB,
  parseGbInput,
  quotaMeterAmount,
  TB,
} from './byte-units';

it.each([
  [0, '0 B'],
  [1023, '1023 B'],
  [1024, '1 KB'],
  [MB, '1 MB'],
  [GB, '1 GB'],
  [TB, '1 TB'],
  [2_048_000 * MB, '2 TB'],
  [9_007_199_254_740_993n, '8192 TB'],
] as const)('formats %s in binary byte units', (value, label) => {
  expect(formatBytes(value)).toBe(label);
  expect(formatBytes(String(value))).toBe(label);
});

it('formats rates and chart values and preserves unknown readings', () => {
  expect(byteAmount(2_048_000 * MB)).toEqual({ value: 2, unit: 'TB', decimals: 0 });
  expect(formatByteRate(1.5 * GB)).toBe('1.5 GB/s');
  expect(formatByteRate(0)).toBe('0 B/s');
  expect(formatByteRate(undefined)).toBe('未知');
  expect(formatBytes('1e3')).toBe('未知');
  expect(formatBytes(null, '—')).toBe('—');
});

it.each([
  [1n, '1 B', 0],
  [1536n, '1.5 KB', 1],
  [500_000_000_000n, '465.66 GB', 2],
  [536_870_912_000n, '500 GB', 0],
  [2_048_000n * BigInt(MB), '1.95 TB', 2],
] as const)('keeps the quota label and meter consistent for %s bytes', (bytes, label, digits) => {
  const meter = quotaMeterAmount(bytes);
  const amount = meter(Number(bytes));
  expect(formatQuotaBytes(String(bytes))).toBe(label);
  expect(`${amount.value.toFixed(amount.decimals)} ${amount.unit}`).toBe(label);
  expect(amount.decimals).toBe(digits);
  expect(meter(1.234 * GB)).toEqual(byteAmount(1.234 * GB));
});

it('round-trips existing quotas without changing the stored byte count', () => {
  const max = 9223372036854775807n;
  for (const bytes of [0n, 1n, 1_000_000_000n, BigInt(TB), max]) {
    expect(parseGbInput(bytesToGbInput(String(bytes)), max)).toBe(bytes);
  }
  expect(() => parseGbInput('0.0000000001', max)).toThrow();
});
