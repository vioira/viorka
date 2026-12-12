import { useEffect, useState } from 'react';
import type { RegistrationToken } from '@/api/registration';
import { CopyButton } from '@/components/arc/copy-button/copy-button';
import { Input } from '@/components/arc/input/input';

function TokenExpiry({ expiresAt }: { expiresAt: string }) {
  const [remaining, setRemaining] = useState<number>();
  useEffect(() => {
    const expiry = Date.parse(expiresAt);
    const update = () => setRemaining(Math.max(0, Math.ceil((expiry - Date.now()) / 1000)));
    update();
    const timer = window.setInterval(update, 1000);
    return () => window.clearInterval(timer);
  }, [expiresAt]);

  const date = new Date(expiresAt).toLocaleString('zh-CN');
  const twoDigits = (n: number) => String(n).padStart(2, '0');
  let label = `有效至 ${date}`;
  if (remaining !== undefined) {
    const minutes = Math.floor(remaining / 60) % 60;
    label =
      remaining >= 3600
        ? `有效期剩余 ${Math.floor(remaining / 3600)} 小时 ${minutes} 分钟`
        : `有效期剩余 ${twoDigits(minutes)}:${twoDigits(remaining % 60)}`;
  }
  return (
    <time dateTime={expiresAt} title={`有效至 ${date}`}>
      {label}
    </time>
  );
}

export function RegistrationSummary({
  expiresAt,
  batch,
}: {
  expiresAt: string;
  batch?: Pick<RegistrationToken, 'max_uses' | 'used_count'>;
}) {
  return (
    <div className="flex flex-wrap justify-between gap-2 text-(length:--text-sm) text-text-secondary tabular-nums">
      <span>
        {batch
          ? `已注册 ${batch.used_count} / ${batch.max_uses}，剩余 ${batch.max_uses - batch.used_count} 个名额`
          : '一次性令牌，关闭或到期后清除明文'}
      </span>
      <TokenExpiry expiresAt={expiresAt} />
    </div>
  );
}

export function EnrollmentToken({ token }: { token: string }) {
  return (
    <div className="flex items-end gap-2">
      <div className="min-w-0 flex-1">
        <Input
          label="注册令牌"
          readOnly
          autoComplete="off"
          spellCheck={false}
          value={token}
          onFocus={(event) => event.currentTarget.select()}
        />
      </div>
      <CopyButton iconOnly className="shrink-0" value={token} label="复制注册令牌" />
    </div>
  );
}
