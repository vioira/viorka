import type { Enrollment } from '@/api/registration-tokens';
import { CopyButton } from '@/components/arc/copy-button/copy-button';
import { Input } from '@/components/arc/input/input';

export function EnrollmentToken({ enrollment }: { enrollment: Enrollment }) {
  return (
    <div className="space-y-2">
      <div className="flex items-end gap-2">
        <div className="min-w-0 flex-1">
          <Input
            label="注册令牌"
            readOnly
            value={enrollment.token}
            onFocus={(event) => event.currentTarget.select()}
          />
        </div>
        <CopyButton iconOnly className="shrink-0" value={enrollment.token} label="复制注册令牌" />
      </div>
      <div className="flex justify-between flex-wrap">
        <p className="text-(length:--text-xs) text-text-secondary">
          明文仅在此弹框中显示，关闭或到期后清除，可重新生成。
        </p>
        <p className="text-(length:--text-xs) text-text-secondary">
          到期时间：
          <time className="tabular-nums" dateTime={enrollment.expires_at}>
            {new Date(enrollment.expires_at).toLocaleString('zh-CN')}
          </time>
        </p>
      </div>
    </div>
  );
}
