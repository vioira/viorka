import { expect, it } from 'vitest';
import {
  byteAmount,
  bytesToGbInput,
  formatByteRate,
  formatBytes,
  GB,
  MB,
  parseGbInput,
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

it('round-trips existing quotas without changing the stored byte count', () => {
  const max = 9223372036854775807n;
  for (const bytes of [0n, 1n, 1_000_000_000n, BigInt(TB), max]) {
    expect(parseGbInput(bytesToGbInput(String(bytes)), max)).toBe(bytes);
  }
  expect(() => parseGbInput('0.0000000001', max)).toThrow();
});
