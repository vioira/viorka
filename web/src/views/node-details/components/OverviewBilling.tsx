import { ArrowRight } from 'lucide-react';
import { billingPeriods, type NodeBilling } from '@/api/node-billing';
import { Badge, type BadgeTone } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { nodeCost, nodeExpiry, nodeExpiryCompact } from '@/utils/node-assets';

const symbols = { CNY: '¥', USD: '$', EUR: '€', JPY: 'JP¥' };
const DAY_MS = 86_400_000;

function feeAmounts(billing: NodeBilling) {
  const { price, currency, period_months: months } = billing;
  if (price === undefined || !currency || !months) return;
  const symbol = symbols[currency];
  const digits = currency === 'JPY' ? 0 : 2;
  const [whole, fraction = ''] = price.split('.');
  const minor = BigInt(whole + fraction.padEnd(digits, '0'));
  if (minor === 0n) return;
  // Divide the original price for each estimate, rounding only the final minor unit.
  function amount(divisor: number) {
    const rounded = (minor + BigInt(Math.floor(divisor / 2))) / BigInt(divisor);
    const scale = 10n ** BigInt(digits);
    const major = (rounded / scale).toLocaleString('zh-CN');
    const decimal = digits ? `.${String(rounded % scale).padStart(digits, '0')}` : '';
    return `${symbol}${major}${decimal}`;
  }
  return { total: amount(1), monthly: amount(months), daily: amount(months * 30), months };
}

function expiryMeta(
  billing: NodeBilling | undefined,
  now: number,
): { badge?: { tone: BadgeTone; label: string }; valueClass: string } {
  if (!billing?.expires_at || now <= 0) return { valueClass: 'text-foreground' };
  const target = Date.parse(billing.expires_at);
  if (!Number.isFinite(target)) return { valueClass: 'text-foreground' };
  const diff = target - now;
  if (diff <= 0) {
    return {
      badge: { tone: 'danger', label: nodeExpiryCompact(billing, now) },
      valueClass: 'text-(--status-negative-text)',
    };
  }
  if (diff <= 7 * DAY_MS) {
    return {
      badge: { tone: 'warning', label: nodeExpiryCompact(billing, now) },
      valueClass: 'text-(--status-warning-text)',
    };
  }
  if (diff <= 30 * DAY_MS) {
    return {
      badge: { tone: 'neutral', label: nodeExpiryCompact(billing, now) },
      valueClass: 'text-foreground',
    };
  }
  return { valueClass: 'text-foreground' };
}

export default function OverviewBilling({
  billing,
  now,
  onEdit,
}: {
  billing?: NodeBilling;
  now: number;
  onEdit?: () => void;
}) {
  const fee = billing && feeAmounts(billing);
  const empty = fee ? undefined : nodeCost(billing);
  const expiry = expiryMeta(billing, now);

  return (
    <section aria-label="费用与续期" className="v-card space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="v-card-title">费用与续期</h2>
          {expiry.badge && (
            <Badge tone={expiry.badge.tone} pill>
              {expiry.badge.label}
            </Badge>
          )}
        </div>
        {onEdit && (
          <Button variant="ghost" size="sm" onClick={onEdit}>
            编辑账期
            <ArrowRight size={14} aria-hidden="true" />
          </Button>
        )}
      </div>

      <dl className="space-y-3">
        <div className="grid min-w-0 grid-cols-2 gap-3">
          <div className="min-w-0">
            <dt className="text-(length:--text-xs) text-text-secondary">每期资费</dt>
            <dd className="mt-1 flex flex-wrap items-baseline gap-x-1">
              <span className="wrap-anywhere text-(length:--text-lg) font-medium text-foreground tabular-nums">
                {fee?.total ?? empty}
              </span>
              {fee && (
                <span className="text-(length:--text-xs) text-text-secondary">
                  / {billingPeriods[fee.months]}
                </span>
              )}
            </dd>
            {fee && (
              <dd className="mt-0.5 text-(length:--text-xs) text-text-secondary tabular-nums">
                每 {fee.months} 个月结算一次
              </dd>
            )}
          </div>

          <div className="min-w-0">
            <dt className="text-(length:--text-xs) text-text-secondary">折合月付成本</dt>
            <dd className="mt-1 flex flex-wrap items-baseline gap-x-1">
              <span className="wrap-anywhere text-(length:--text-lg) font-medium text-foreground tabular-nums">
                {fee?.monthly ?? empty}
              </span>
              {fee && <span className="text-(length:--text-xs) text-text-secondary">/ 月</span>}
            </dd>
            {fee && (
              <dd className="mt-0.5 text-(length:--text-xs) text-text-secondary tabular-nums">
                约 {fee.daily} / 天
              </dd>
            )}
          </div>
        </div>

        <div className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1 border-t border-border-subtle pt-3">
          <dt className="text-(length:--text-xs) text-text-secondary">租约到期时间</dt>
          <dd className={`text-(length:--text-sm) font-medium tabular-nums ${expiry.valueClass}`}>
            {nodeExpiry(billing, now, true)}
          </dd>
        </div>
      </dl>
    </section>
  );
}
