import { billingPeriods, type NodeBilling } from '@/api/node-billing';
import type { NodeRecord } from '@/api/nodes';

const currencySymbols: Readonly<Record<string, string>> = {
  CNY: '¥',
  USD: '$',
  EUR: '€',
  JPY: 'JP¥',
};
const periodUnits: Readonly<Record<number, string>> = billingPeriods;

export function rentalAmount(price: string | number, currency: string) {
  // Keep the original decimal string exact. Only calculated amounts need rounding.
  const amount =
    typeof price === 'number'
      ? price.toLocaleString('zh-CN', { maximumFractionDigits: currency === 'JPY' ? 0 : 2 })
      : price.includes('.')
        ? price.replace(/\.?0+$/, '')
        : price;
  return `${currencySymbols[currency] ?? currency}${amount}`;
}

export function rentalPrice({
  price,
  currency,
  months,
}: {
  price: string | number | null;
  currency: string;
  months: number | null;
}) {
  if (price == null || Number(price) === 0) return '免费';
  const amount = rentalAmount(price, currency);
  if (!months) return amount;
  return `${amount} / ${periodUnits[months] ?? `${months} 个月`}`;
}

export function nodeCost(billing?: NodeBilling) {
  if (!billing) return '尚未读取';
  return rentalPrice({
    price: billing.price ?? null,
    currency: billing.currency ?? '',
    months: billing.period_months ?? null,
  });
}

export function nodeUptime(node: NodeRecord | null, now: number) {
  const { duration, sampleHint } = nodeUptimeParts(node, now);
  return sampleHint ? `${duration}（${sampleHint}）` : duration;
}

export function nodeUptimeParts(node: NodeRecord | null, now: number) {
  if (!node) return { duration: '尚未读取' };
  if (node.uptime_seconds === undefined || !node.uptime_sampled_at) return { duration: '暂无数据' };
  const seconds = Math.floor(node.uptime_seconds);
  const days = Math.floor(seconds / 86400);
  const hours = Math.floor(seconds / 3600) % 24;
  const minutes = Math.floor(seconds / 60) % 60;
  const duration = days
    ? `${days} 天 ${hours} 小时`
    : hours
      ? `${hours} 小时 ${minutes} 分钟`
      : minutes
        ? `${minutes} 分钟`
        : `${seconds} 秒`;
  if (node.state !== 'online' || now - Date.parse(node.uptime_sampled_at) >= 15 * 60000) {
    return { duration, sampleHint: `上次采样 ${localTime(node.uptime_sampled_at)}` };
  }
  return { duration };
}

const dateFields = { year: 'numeric', month: '2-digit', day: '2-digit' } as const;
const dateFormat = new Intl.DateTimeFormat('zh-CN', dateFields);
const shortDateTimeFormat = new Intl.DateTimeFormat('zh-CN', {
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  hour12: false,
});
const minuteFormat = new Intl.DateTimeFormat('zh-CN', {
  ...dateFields,
  hour: '2-digit',
  minute: '2-digit',
  hour12: false,
});
function localTime(utc: string, dateOnly = false) {
  return (dateOnly ? dateFormat : minuteFormat).format(new Date(utc));
}
export function nodeExpiry(billing: NodeBilling | undefined, now: number, dateOnly = false) {
  if (!billing) return '尚未读取';
  if (!billing.expires_at) return '永不过期';
  const time = localTime(billing.expires_at, dateOnly);
  return Date.parse(billing.expires_at) <= now ? `已到期 ${time}` : time;
}

const DAY_MS = 86400000;
const THIRTY_DAYS_MS = 30 * DAY_MS;

export function nodeExpiryCompact(billing: NodeBilling | undefined, now: number): string {
  if (!billing) return '尚未读取';
  if (!billing.expires_at) return '永不过期';
  const target = Date.parse(billing.expires_at);
  if (!Number.isFinite(target) || now <= 0) return nodeExpiry(billing, now, true);
  const diff = target - now;
  if (diff <= 0) {
    const overdueDays = Math.floor(-diff / DAY_MS);
    return overdueDays > 0 ? `已到期 ${overdueDays} 天` : '已到期';
  }
  if (diff <= THIRTY_DAYS_MS) {
    return `剩余 ${Math.ceil(diff / DAY_MS)} 天`;
  }
  return localTime(billing.expires_at, true);
}

export function nodeLastSeenCompact(lastSeenAt: string | undefined, now: number): string {
  if (!lastSeenAt) return '尚未上报';
  const seen = Date.parse(lastSeenAt);
  if (!Number.isFinite(seen)) return '尚未上报';
  if (now <= 0) return shortDateTimeFormat.format(new Date(seen));
  const diffSec = Math.floor((now - seen) / 1000);
  if (diffSec < 60) return '刚刚';
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)} 分钟前`;
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)} 小时前`;
  if (diffSec < 7 * 86400) return `${Math.floor(diffSec / 86400)} 天前`;
  return shortDateTimeFormat.format(new Date(seen));
}

const pad = (v: number) => String(v).padStart(2, '0');

export function localDate(date: Date) {
  return `${String(date.getFullYear()).padStart(4, '0')}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
}
