import { QrCode, RefreshCw } from 'lucide-react';
import { useRef, useState } from 'react';
import QRCode from 'react-qr-code';
import { useLoaderData, useNavigate } from 'react-router';
import { logout } from '@/api/auth';
import { ApiError } from '@/api/client';
import type { UserQuota } from '@/api/members';
import { bytes } from '@/api/monitoring';
import { type SubscriptionFormat, subscriptionFormats } from '@/api/subscriptions';
import { Badge, type BadgeTone } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { CopyButton } from '@/components/arc/copy-button/copy-button';
import { Input } from '@/components/arc/input/input';
import InitialSkeleton from '@/components/initial-skeleton';
import { quotaStatus } from '@/components/member-quota-fields';
import { endpointText } from '@/components/proxy/relay-meta';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import ChangePasswordDialog from '@/layouts/ChangePasswordDialog';
import type { requireMember } from '@/router/auth-loaders';
import {
  grantStatusBadge,
  unavailableReasonLabel,
} from '@/views/subscriptions/components/service-meta';
import { useMemberAllocation } from './use-member-allocation';

function QuotaCard({
  title,
  quota,
  footnote,
  idleLabel,
}: {
  title: string;
  quota: UserQuota;
  footnote: string;
  idleLabel?: string;
}) {
  const pct = quota.limit_bytes
    ? Math.min(100, Math.round((quota.used_bytes / quota.limit_bytes) * 100))
    : 0;
  const tone: BadgeTone = idleLabel ? 'neutral' : quota.status === 'active' ? 'success' : 'danger';
  const barColor =
    quota.status !== 'active' ? 'var(--danger)' : pct >= 85 ? 'var(--warning)' : 'var(--accent)';

  return (
    <section className="v-card space-y-3" aria-label={title}>
      <div className="flex items-center justify-between gap-2">
        <h2 className="text-(length:--text-sm) font-medium text-foreground">{title}</h2>
        <Badge size="sm" tone={tone}>
          {idleLabel ?? quotaStatus[quota.status]}
        </Badge>
      </div>
      <p className="text-(length:--text-xl) font-medium tabular-nums text-foreground">
        {bytes(quota.used_bytes)}
        <span className="ml-1.5 text-(length:--text-xs) font-normal text-text-secondary">
          / {quota.limit_bytes ? bytes(quota.limit_bytes) : '不限量'}
        </span>
      </p>
      <div className="h-1.5 w-full overflow-hidden rounded-full bg-(--usage-track)">
        <div
          className="h-full rounded-full transition-all duration-200"
          style={{ width: `${pct}%`, backgroundColor: barColor }}
        />
      </div>
      <p className="text-(length:--text-xs) text-text-secondary">
        每月 {quota.reset_day} 日 UTC 00:00（北京时间 08:00）重置，短月取月末。
        {quota.expires_at ? `有效至 ${quota.expires_at}（含当天）。` : '长期有效。'}
      </p>
      <p className="text-(length:--text-xs) text-text-secondary">{footnote}</p>
    </section>
  );
}

export default function MemberPage() {
  const session = useLoaderData<typeof requireMember>();
  const { data, loading, refresh } = useMemberAllocation();
  const passwordButton = useRef<HTMLButtonElement>(null);
  const [passwordOpen, setPasswordOpen] = useState(false);
  const [signingOut, setSigningOut] = useState(false);
  const [selectedFormat, setSelectedFormat] = useState<'auto' | SubscriptionFormat>('auto');
  const [showQr, setShowQr] = useState(false);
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

  const sub = data?.subscription;
  const activeUrl = sub?.url
    ? selectedFormat === 'auto'
      ? sub.url
      : (sub.format_urls?.[selectedFormat] ?? sub.url)
    : '';
  const enabledFormats = subscriptionFormats.filter((fmt) =>
    Boolean(sub?.format_urls?.[fmt.value]),
  );

  return (
    <main className="mx-auto min-h-svh max-w-3xl space-y-6 p-6">
      <header className="flex flex-wrap items-center justify-between gap-4">
        <div className="min-w-0">
          <h1 className="font-title text-(length:--text-2xl) font-medium">我的服务</h1>
          <p className="break-all text-(length:--text-sm) text-text-secondary">
            {session.user.username}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button type="button" variant="secondary" loading={loading} onClick={refresh}>
            <RefreshCw size={15} strokeWidth={1.75} aria-hidden="true" />
            刷新状态
          </Button>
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

      {!data && loading && <InitialSkeleton label="正在读取分配的服务" lines={6} />}

      {data && (
        <>
          {/* Personal Subscription Link Card */}
          <section className="v-card space-y-4" aria-labelledby="my-sub-link">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2 id="my-sub-link" className="v-card-title">
                个人订阅链接
              </h2>
              <Badge
                size="sm"
                tone={!sub ? 'neutral' : sub.revoked || !sub.url ? 'warning' : 'success'}
              >
                {!sub ? '尚未开通' : sub.revoked || !sub.url ? '暂不可用' : '有效'}
              </Badge>
            </div>

            {!sub ? (
              <p className="text-(length:--text-sm) text-text-secondary">
                管理员尚未为您开通个人订阅。开通后可在此处一键复制各客户端配置链接。
              </p>
            ) : !activeUrl ? (
              <p className="text-(length:--text-sm) text-text-secondary">
                订阅链接当前不可用或已吊销，请联系管理员重新签发。
              </p>
            ) : (
              <div className="space-y-3">
                {enabledFormats.length > 0 && (
                  <div className="flex flex-wrap gap-1.5">
                    <button
                      type="button"
                      onClick={() => setSelectedFormat('auto')}
                      className={`rounded-(--radius-control) border-[1px] px-2.5 py-1 text-(length:--text-xs) transition-colors ${
                        selectedFormat === 'auto'
                          ? 'border-(--table-row-selected-border) bg-(--accent-subtle) font-medium text-foreground'
                          : 'border-border bg-surface text-text-secondary hover:text-foreground'
                      }`}
                    >
                      自动识别
                    </button>
                    {enabledFormats.map((fmt) => {
                      const active = selectedFormat === fmt.value;
                      return (
                        <button
                          key={fmt.value}
                          type="button"
                          onClick={() => setSelectedFormat(fmt.value)}
                          className={`rounded-(--radius-control) border-[1px] px-2.5 py-1 text-(length:--text-xs) transition-colors ${
                            active
                              ? 'border-(--table-row-selected-border) bg-(--accent-subtle) font-medium text-foreground'
                              : 'border-border bg-surface text-text-secondary hover:text-foreground'
                          }`}
                        >
                          {fmt.label}
                        </button>
                      );
                    })}
                  </div>
                )}

                <div className="flex flex-wrap items-center gap-2">
                  <div className="min-w-0 flex-1">
                    <Input
                      label={`${sub.name} 的订阅链接`}
                      hideLabel
                      readOnly
                      value={activeUrl}
                      onFocus={(e) => e.currentTarget.select()}
                    />
                  </div>
                  <CopyButton value={activeUrl} label="复制链接" />
                  <Button
                    type="button"
                    size="sm"
                    variant="secondary"
                    onClick={() => setShowQr((v) => !v)}
                  >
                    <QrCode size={14} strokeWidth={1.75} aria-hidden="true" />
                    {showQr ? '隐藏二维码' : '二维码'}
                  </Button>
                </div>

                {showQr && (
                  <div className="flex flex-wrap items-center gap-4 rounded-(--radius-control) border-[1px] border-border bg-background p-4">
                    <div className="rounded-(--radius-control) border-[1px] border-border bg-white p-2.5">
                      <QRCode value={activeUrl} size={116} />
                    </div>
                    <div className="min-w-0 flex-1 space-y-1 text-(length:--text-xs) text-text-secondary">
                      <p className="font-medium text-foreground">客户端扫码导入</p>
                      <p>
                        不同客户端格式或多设备导入均沿用同一份授权与计量，刷新配置不消耗流量额度。请勿将链接分享给他人。
                      </p>
                    </div>
                  </div>
                )}

                {!showQr && (
                  <p className="text-(length:--text-xs) text-text-secondary">
                    不同客户端格式或多设备导入均沿用同一份授权，刷新订阅不消耗流量额度。如疑似泄露请联系管理员轮换链接与入站凭据。
                  </p>
                )}
              </div>
            )}
          </section>

          {/* Dual Quota Summary */}
          <div className="grid gap-4 sm:grid-cols-2">
            <QuotaCard
              title="订阅额度"
              quota={data.subscription_quota}
              footnote="直连已关联服务及经中转访问落地时，落地凭据流量计入订阅额度。"
            />
            <QuotaCard
              title="独享中转额度"
              quota={data.relay_quota}
              idleLabel={data.relay_routes.length === 0 ? '未分配中转' : undefined}
              footnote="经本人独享中转入口访问时，入口与落地分别计入各自额度，互不相加。"
            />
          </div>

          {/* Services & Relays Details */}
          <section className="v-card space-y-5" aria-labelledby="my-services">
            <h2 id="my-services" className="v-card-title">
              服务状态明细
            </h2>

            <div className="space-y-2.5">
              <h3 className="text-(length:--text-xs) font-medium text-text-secondary">
                直连代理服务
              </h3>
              {sub?.services.length ? (
                <ul className="divide-y divide-border-subtle rounded-(--radius-control) border-[1px] border-border bg-background">
                  {sub.services.map((service) => {
                    const { label, tone } = grantStatusBadge(
                      service.status,
                      service.reason,
                      '可用',
                      '待生效',
                    );
                    return (
                      <li
                        key={`${service.engine_id}:${service.id}`}
                        className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-3"
                      >
                        <div className="min-w-0 space-y-0.5">
                          <p className="break-all text-(length:--text-sm) font-medium text-foreground">
                            {service.node_name} / {service.name || service.id}
                          </p>
                          <p className="text-(length:--text-xs) text-text-secondary">
                            {service.status === 'available'
                              ? '已生效，可导出'
                              : unavailableReasonLabel(service.reason ?? '')}
                            {service.meter_sampled_at
                              ? `，最近计量 ${new Date(service.meter_sampled_at).toLocaleString()}`
                              : ''}
                          </p>
                        </div>
                        <Badge role="status" tone={tone} className="shrink-0">
                          {label}
                        </Badge>
                      </li>
                    );
                  })}
                </ul>
              ) : (
                <p className="text-(length:--text-sm) text-text-secondary">尚未关联代理服务。</p>
              )}
            </div>

            {data.relay_routes.length > 0 && (
              <div className="space-y-2.5 border-t-[1px] border-border-subtle pt-4">
                <h3 className="text-(length:--text-xs) font-medium text-text-secondary">
                  独享中转入口
                </h3>
                <ul className="divide-y divide-border-subtle rounded-(--radius-control) border-[1px] border-border bg-background">
                  {data.relay_routes.map((r) => {
                    const tone: BadgeTone =
                      r.status === 'available'
                        ? 'success'
                        : r.status === 'pending'
                          ? 'warning'
                          : 'danger';
                    return (
                      <li
                        key={r.id}
                        className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-3"
                      >
                        <div className="min-w-0 space-y-0.5">
                          <p className="break-all text-(length:--text-sm) font-medium text-foreground">
                            {r.name || r.id}
                          </p>
                          <p className="font-mono text-(length:--text-xs) tabular-nums text-text-secondary">
                            {r.public_host && r.public_port
                              ? endpointText({ host: r.public_host, port: r.public_port })
                              : '尚无可用入口'}
                          </p>
                          {r.reason && (
                            <p className="text-(length:--text-xs) text-(--danger)">
                              {unavailableReasonLabel(r.reason)}
                            </p>
                          )}
                        </div>
                        {r.status && (
                          <Badge size="sm" tone={tone} className="shrink-0">
                            {r.status === 'available'
                              ? '可用'
                              : r.status === 'pending'
                                ? '待生效'
                                : '已暂停'}
                          </Badge>
                        )}
                      </li>
                    );
                  })}
                </ul>
              </div>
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
