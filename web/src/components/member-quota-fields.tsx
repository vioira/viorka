import type { QuotaPolicy, UserQuota } from '@/api/members';
import { bytes } from '@/api/monitoring';
import { Input } from '@/components/arc/input/input';

export const quotaStatus = {
  active: '额度可用',
  exhausted: '已暂停，额度用尽',
  expired: '已暂停，已到期',
};

export function quotaDraft(quota?: QuotaPolicy) {
  const bytesText = String(quota?.limit_bytes || 0).padStart(10, '0');
  const whole = Number(bytesText.slice(0, -9));
  const fraction = bytesText.slice(-9).replace(/0+$/, '');
  return {
    gigabytes: quota?.limit_bytes ? whole + (fraction ? `.${fraction}` : '') : '',
    day: String(quota?.reset_day ?? 1),
    expires: quota?.expires_at ?? '',
  };
}

export function quotaPolicy(draft: ReturnType<typeof quotaDraft>): QuotaPolicy {
  if (draft.gigabytes && !/^(?:\d+(?:\.\d{0,9})?|\.\d{1,9})$/.test(draft.gigabytes))
    throw new Error('流量上限需为非负数，最多 9 位小数。');
  const [whole, fraction = ''] = draft.gigabytes.split('.');
  const limit = Number(whole + fraction.padEnd(9, '0'));
  if (!Number.isSafeInteger(limit)) throw new Error('流量上限超出可用范围。');
  return { limit_bytes: limit, reset_day: Number(draft.day), expires_at: draft.expires };
}

export default function QuotaFields({
  label,
  draft,
  initial,
  onChange,
}: {
  label: string;
  draft: ReturnType<typeof quotaDraft>;
  initial?: UserQuota;
  onChange: (next: ReturnType<typeof quotaDraft>) => void;
}) {
  return (
    <fieldset className="min-w-0 space-y-4">
      <legend className="font-medium">{label}</legend>
      {initial && (
        <p className="text-sm tabular-nums text-text-secondary">
          本期已用 {bytes(initial.used_bytes)} /{' '}
          {initial.limit_bytes ? bytes(initial.limit_bytes) : '不限量'}，
          {quotaStatus[initial.status]}
        </p>
      )}
      <Input
        label="流量上限（GB）"
        inputMode="decimal"
        maxLength={32}
        description="留空或填 0 表示不限量。"
        value={draft.gigabytes}
        onChange={(e) => onChange({ ...draft, gigabytes: e.target.value })}
      />
      <div className="grid min-w-0 gap-4 sm:grid-cols-2">
        <Input
          label="每月重置日"
          type="number"
          min="1"
          max="31"
          required
          value={draft.day}
          onChange={(e) => onChange({ ...draft, day: e.target.value })}
        />
        <Input
          label="到期日（含当天）"
          type="date"
          value={draft.expires}
          onChange={(e) => onChange({ ...draft, expires: e.target.value })}
        />
      </div>
    </fieldset>
  );
}
