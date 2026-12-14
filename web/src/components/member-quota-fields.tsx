import type { QuotaPolicy, UserQuota } from '@/api/members';
import { Input } from '@/components/arc/input/input';
import { DateField } from '@/components/date-time-fields';
import { bytesToGbInput, formatBytes, parseGbInput } from '@/utils/byte-units';

export const quotaStatus = {
  active: '额度可用',
  exhausted: '已暂停，额度用尽',
  expired: '已暂停，已到期',
};

export function quotaDraft(quota?: QuotaPolicy) {
  return {
    gigabytes: quota?.limit_bytes ? bytesToGbInput(quota.limit_bytes) : '',
    day: String(quota?.reset_day ?? 1),
    expires: quota?.expires_at ?? '',
  };
}

export function quotaPolicy(draft: ReturnType<typeof quotaDraft>): QuotaPolicy {
  const limit = draft.gigabytes
    ? Number(parseGbInput(draft.gigabytes, BigInt(Number.MAX_SAFE_INTEGER)))
    : 0;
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
    <fieldset className="@container min-w-0 space-y-4">
      <legend className="font-medium">{label}</legend>
      {initial && (
        <p className="text-sm tabular-nums text-text-secondary">
          本期已用 {formatBytes(initial.used_bytes)} /{' '}
          {initial.limit_bytes ? formatBytes(initial.limit_bytes) : '不限量'}，
          {quotaStatus[initial.status]}
        </p>
      )}
      <Input
        label="流量上限（GB）"
        inputMode="decimal"
        maxLength={38}
        description="1 GB = 1024 MB。留空或填 0 表示不限量。"
        value={draft.gigabytes}
        onChange={(e) => onChange({ ...draft, gigabytes: e.target.value })}
      />
      <div className="grid min-w-0 grid-cols-1 gap-4 @md:grid-cols-2">
        <Input
          label="每月重置日"
          type="number"
          min="1"
          max="31"
          required
          value={draft.day}
          onChange={(e) => onChange({ ...draft, day: e.target.value })}
        />
        <DateField
          label="到期日（含当天）"
          placeholder="永不过期"
          value={draft.expires}
          onChange={(expires) => onChange({ ...draft, expires })}
        />
      </div>
    </fieldset>
  );
}
