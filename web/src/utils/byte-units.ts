const KB = 1024;
export const MB = KB * 1024;
export const GB = MB * 1024;
export const TB = GB * 1024;

const scales = [
  { unit: 'TB', divisor: TB },
  { unit: 'GB', divisor: GB },
  { unit: 'MB', divisor: MB },
  { unit: 'KB', divisor: KB },
] as const;

export function byteAmount(bytes: number) {
  const { unit, divisor } = scales.find((scale) => bytes >= scale.divisor) ?? {
    unit: 'B',
    divisor: 1,
  };
  const value = unit === 'B' ? Math.round(bytes) : Math.round((bytes / divisor) * 10) / 10;
  return { value, unit, decimals: Number(!Number.isInteger(value)) };
}

export function formatBytes(bytes: number | bigint | string | null | undefined, fallback = '未知') {
  if (bytes == null) return fallback;
  if (typeof bytes === 'number') {
    if (!Number.isFinite(bytes) || bytes < 0) return fallback;
    const { value, unit } = byteAmount(bytes);
    return `${value} ${unit}`;
  }
  if (typeof bytes === 'string' && !/^\d+$/.test(bytes)) return fallback;
  const count = BigInt(bytes);
  if (count < 0n) return fallback;
  const scale = scales.find(({ divisor }) => count >= divisor);
  if (!scale) return `${count} B`;
  const divisor = BigInt(scale.divisor);
  const tenths = (count * 10n + divisor / 2n) / divisor;
  const part = tenths % 10n;
  return `${tenths / 10n}${part ? `.${part}` : ''} ${scale.unit}`;
}

export function formatByteRate(bytes: number | null | undefined, fallback = '未知') {
  if (bytes == null || !Number.isFinite(bytes) || bytes < 0) return fallback;
  return `${formatBytes(bytes)}/s`;
}

const gibibyte = BigInt(GB);

function quotaHundredths(count: bigint, divisor: bigint) {
  return (count * 100n + divisor / 2n) / divisor;
}

export function quotaGbInput(bytes: string) {
  const count = BigInt(bytes);
  const hundredths = quotaHundredths(count, gibibyte);
  // Zero means unlimited. Even the smallest positive quota must stay distinct.
  if (count > 0n && hundredths === 0n) return '<0.01';
  return String(Number(hundredths) / 100);
}

function quotaAmount(bytes: bigint) {
  const scale = scales.find(({ divisor }) => bytes >= divisor);
  if (!scale) return byteAmount(Number(bytes));
  const hundredths = quotaHundredths(bytes, BigInt(scale.divisor));
  const decimals = hundredths % 100n === 0n ? 0 : hundredths % 10n === 0n ? 1 : 2;
  return { value: Number(hundredths) / 100, unit: scale.unit, decimals };
}

export function formatQuotaBytes(bytes: bigint | string | undefined) {
  if (bytes === undefined) return '未知';
  const { value, unit } = quotaAmount(BigInt(bytes));
  return `${value} ${unit}`;
}

// UsageMeter shares one formatter for the limit and the live readings.
export function quotaMeterAmount(bytes: bigint | string | undefined) {
  if (bytes === undefined || BigInt(bytes) === 0n) return byteAmount;
  const limit = Number(bytes);
  const amount = quotaAmount(BigInt(bytes));
  return (value: number) => (value === limit ? amount : byteAmount(value));
}

// A denominator of 2^30 needs at most 30 decimal places for an exact round trip.
const gbPrecision = 10n ** 30n;

export function bytesToGbInput(bytes: string | number) {
  const count = BigInt(bytes);
  const fraction = (((count % gibibyte) * gbPrecision) / gibibyte)
    .toString()
    .padStart(30, '0')
    .replace(/0+$/, '');
  return `${count / gibibyte}${fraction ? `.${fraction}` : ''}`;
}

export function parseGbInput(value: string, maxBytes: bigint) {
  if (!/^(?:\d+(?:\.\d{0,30})?|\.\d{1,30})$/.test(value))
    throw new Error('请输入非负的 GB 数值，最多 30 位小数。');
  const [whole, part = ''] = value.split('.');
  const numerator = BigInt(whole + part.padEnd(30, '0')) * gibibyte;
  if (numerator > maxBytes * gbPrecision) throw new Error('流量值超出支持范围。');
  const bytes = (numerator + gbPrecision / 2n) / gbPrecision;
  if (bytes === 0n && numerator !== 0n) throw new Error('流量最小可设为 1 字节。');
  return bytes;
}
