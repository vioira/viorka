import { useRef, useState } from 'react';
import { useLoaderData, useNavigate } from 'react-router';
import { logout } from '@/api/auth';
import { ApiError } from '@/api/client';
import { bytes } from '@/api/monitoring';
import type { UserQuota } from '@/api/users';
import { Button } from '@/components/arc/button/button';
import { CopyButton } from '@/components/arc/copy-button/copy-button';
import { Input } from '@/components/arc/input/input';
import InitialSkeleton from '@/components/initial-skeleton';
import { endpointText } from '@/components/proxy/relay-meta';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import ChangePasswordDialog from '@/layouts/ChangePasswordDialog';
import type { requireMember } from '@/router/auth-loaders';
import { quotaStatus } from '@/views/users/components/QuotaFields';
import { useAllocation } from '@/views/users/components/useAllocation';

function QuotaSummary({ quota }: { quota: UserQuota }) {
  return (
    <div className="mb-5 space-y-1">
      <p className="font-medium tabular-nums">
        {bytes(quota.used_bytes)} / {quota.limit_bytes ? bytes(quota.limit_bytes) : '不限量'}
      </p>
      <p className="text-sm text-text-secondary">
        {quotaStatus[quota.status]}。每月 {quota.reset_day} 日重置（UTC，短月取月末）。
        {quota.expires_at ? `有效至 ${quota.expires_at}（含当天）。` : '长期有效。'}
      </p>
    </div>
  );
}

export default function MemberPage() {
  const session = useLoaderData<typeof requireMember>();
  const { data, loading, refresh } = useAllocation();
  const passwordButton = useRef<HTMLButtonElement>(null);
  const [passwordOpen, setPasswordOpen] = useState(false);
  const [signingOut, setSigningOut] = useState(false);
  const [, reportError] = useToastFeedback('error');
  const navigate = useNavigate();
  async function signOut() {
    setSigningOut(true);
    try {
      await logout(session);
      await navigate('/login', { replace: true });
    } catch (e) {
      if (e instanceof ApiError && e.status === 401) await navigate('/login', { replace: true });
      else reportError(e instanceof Error ? e.message : '退出未完成，请重试。');
    } finally {
      setSigningOut(false);
    }
  }
  return (
    <main className="mx-auto min-h-svh max-w-3xl space-y-6 p-6">
      <header className="flex flex-wrap items-center justify-between gap-4">
        <div className="min-w-0">
          <h1 className="font-title text-(length:--text-2xl) font-medium">我的服务</h1>
          <p className="break-all text-sm text-text-secondary">{session.user.username}</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button
            type="button"
            variant="secondary"
            ref={passwordButton}
            onClick={() => setPasswordOpen(true)}
          >
            修改密码
          </Button>
          <Button type="button" variant="secondary" loading={signingOut} onClick={signOut}>
            退出登录
          </Button>
        </div>
      </header>
      <Button type="button" variant="secondary" loading={loading} onClick={refresh}>
        刷新额度
      </Button>
      {!data && loading && <InitialSkeleton label="正在读取分配的服务" lines={6} />}
      {data && (
        <>
          <section className="v-card" aria-labelledby="my-relays">
            <h2 id="my-relays" className="v-card-title mb-4">
              中转隧道
            </h2>
            <QuotaSummary quota={data.relay_quota} />
            {data.relay_routes.length ? (
              <ul className="divide-y divide-border">
                {data.relay_routes.map((r) => (
                  <li
                    key={r.id}
                    className="flex flex-wrap justify-between gap-2 py-3 [overflow-wrap:anywhere]"
                  >
                    <span>{r.name || r.id}</span>
                    <span className="text-sm text-text-secondary">
                      {r.public_host && r.public_port
                        ? endpointText({ host: r.public_host, port: r.public_port })
                        : '尚无可用入口'}
                    </span>
                  </li>
                ))}
              </ul>
            ) : (
              <p className="text-sm text-text-secondary">尚未分配中转隧道。</p>
            )}
          </section>
          <section className="v-card" aria-labelledby="my-subs">
            <h2 id="my-subs" className="v-card-title mb-4">
              关联订阅
            </h2>
            <QuotaSummary quota={data.subscription_quota} />
            {data.subscriptions.length ? (
              <ul className="divide-y divide-border">
                {data.subscriptions.map((s) => (
                  <li key={s.id} className="space-y-2 py-3">
                    <div className="flex flex-wrap items-center justify-between gap-3">
                      <span className="break-all">{s.name}</span>
                      {s.url && <CopyButton value={s.url} label="复制订阅链接" />}
                    </div>
                    {s.url ? (
                      <Input
                        label={`${s.name} 的订阅链接`}
                        hideLabel
                        readOnly
                        value={s.url}
                        onFocus={(e) => e.currentTarget.select()}
                      />
                    ) : (
                      <p className="text-sm text-text-secondary">订阅链接暂不可用。</p>
                    )}
                  </li>
                ))}
              </ul>
            ) : (
              <p className="text-sm text-text-secondary">尚未关联订阅。</p>
            )}
          </section>
        </>
      )}
      <ChangePasswordDialog
        session={session}
        open={passwordOpen}
        onOpenChange={setPasswordOpen}
        returnFocus={passwordButton}
      />
    </main>
  );
}
