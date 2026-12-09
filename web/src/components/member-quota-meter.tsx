import type { UserQuota } from '@/api/members';
import { UsageMeter } from '@/components/arc/usage-meter/usage-meter';
import { byteAmount } from '@/utils/byte-units';
export default function MemberQuotaMeter({ quota, label }: { quota: UserQuota; label: string }) {
  return (
    <UsageMeter
      summary
      label={label}
      segments={[{ id: 'used', label: '本期用量', value: quota.used_bytes }]}
      limit={quota.limit_bytes || undefined}
      formatAmount={byteAmount}
      freeLabel="本周期剩余可用"
    />
  );
}
