import type { MemberSummary, MemberTagTone } from '@/api/members';
import type { BadgeTone } from '@/components/arc/badge/badge';

export const MEMBER_TAG_TONES: { value: MemberTagTone; label: string }[] = [
  { value: 'neutral', label: '中性灰' },
  { value: 'success', label: '翠绿' },
  { value: 'info', label: '海蓝' },
  { value: 'warning', label: '琥珀' },
  { value: 'danger', label: '警示红' },
];

export function memberTagPillClass(tone: MemberTagTone, active = false): string {
  const base =
    tone === 'success'
      ? 'border-(--success)/30 bg-(--success-muted) text-(--status-positive-text)'
      : tone === 'info'
        ? 'border-(--info)/30 bg-(--info-muted) text-(--status-information-text)'
        : tone === 'warning'
          ? 'border-(--warning)/35 bg-(--warning-muted) text-(--status-warning-text)'
          : tone === 'danger'
            ? 'border-(--danger)/30 bg-(--danger-muted) text-(--status-negative-text)'
            : 'border-border bg-surface-muted/70 text-text-secondary';
  return active
    ? `${base} border-(--table-row-selected-border)! ring-1 ring-accent/50 font-medium`
    : base;
}

export function memberStatusBadge(
  item: Pick<
    MemberSummary,
    | 'disabled'
    | 'has_subscription'
    | 'subscription_revoked'
    | 'subscription_quota'
    | 'service_pending'
    | 'service_attention'
  >,
): { label: string; tone: BadgeTone } {
  if (item.disabled) return { label: '账号禁用', tone: 'danger' };
  if (!item.has_subscription) return { label: '未开通订阅', tone: 'neutral' };
  if (item.subscription_revoked) return { label: '链接已吊销', tone: 'warning' };
  if (item.subscription_quota.status === 'exhausted')
    return { label: '订阅额度耗尽', tone: 'danger' };
  if (item.subscription_quota.status === 'expired') return { label: '已到期', tone: 'danger' };
  if (item.service_pending > 0)
    return { label: `${item.service_pending} 项待确认`, tone: 'warning' };
  if (item.service_attention > 0)
    return { label: `${item.service_attention} 项异常`, tone: 'danger' };
  return { label: '正常', tone: 'success' };
}
