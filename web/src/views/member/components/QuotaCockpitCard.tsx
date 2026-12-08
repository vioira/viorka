import { useState } from 'react';
import type { MemberPortal, UserQuota } from '@/api/members';
import { Badge, type BadgeTone } from '@/components/arc/badge/badge';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import { quotaStatus } from '@/components/member-quota-fields';
import { formatBytes } from '@/utils/byte-units';
import { computeExpiryDays, computeNextReset } from '../portal-utils';

export interface QuotaCockpitCardProps {
  data: MemberPortal;
}

function quotaPercent(quota: UserQuota): number {
  if (!quota.limit_bytes) return 0;
  return Math.min(100, Math.round((quota.used_bytes / quota.limit_bytes) * 100));
}

export default function QuotaCockpitCard({ data }: QuotaCockpitCardProps) {
  const hasRelays = data.relay_routes.length > 0;
  const [selectedTab, setSelectedTab] = useState<'subscription' | 'relay'>('subscription');
  const activeTab = hasRelays ? selectedTab : 'subscription';
  const isRelay = activeTab === 'relay';
  const quota = isRelay ? data.relay_quota : data.subscription_quota;

  const subPct = quotaPercent(data.subscription_quota);
  const relayPct = quotaPercent(data.relay_quota);
  const pct = isRelay ? relayPct : subPct;
  const remainingBytes = quota.limit_bytes
    ? Math.max(0, quota.limit_bytes - quota.used_bytes)
    : null;

  const resetInfo = computeNextReset(quota.reset_day, data.server_time);
  const expiryDays = computeExpiryDays(quota.expires_at, data.server_time);

  const badgeTone: BadgeTone =
    quota.status !== 'active' ? 'danger' : pct >= 85 ? 'warning' : 'success';
  const badgeText = quota.status === 'active' && pct >= 85 ? '余量预警' : quotaStatus[quota.status];

  const barBackground =
    quota.status !== 'active'
      ? 'var(--danger)'
      : pct >= 85
        ? 'var(--warning)'
        : 'var(--usage-fill)';

  const barWidth = quota.limit_bytes ? (quota.used_bytes > 0 ? Math.max(2, pct) : 0) : 0;

  const topConsumers = !isRelay
    ? (data.subscription?.services ?? [])
        .filter((svc) => (svc.used_bytes ?? 0) > 0)
        .sort((a, b) => (b.used_bytes ?? 0) - (a.used_bytes ?? 0))
        .slice(0, 3)
    : [];

  return (
    <section
      className="v-card flex flex-col justify-between gap-4 lg:col-span-5"
      aria-labelledby="member-quota-title"
    >
      <div className="space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          {hasRelays ? (
            <>
              <h2 id="member-quota-title" className="sr-only">
                流量与配额
              </h2>
              <SegmentedControl
                label="额度类型切换"
                value={activeTab}
                onValueChange={(next) =>
                  setSelectedTab(next === 'relay' ? 'relay' : 'subscription')
                }
                options={[
                  {
                    value: 'subscription',
                    label: '订阅额度',
                    accessory: data.subscription_quota.limit_bytes ? (
                      <span className="tabular-nums">{subPct}%</span>
                    ) : undefined,
                  },
                  {
                    value: 'relay',
                    label: '独享中转',
                    accessory: data.relay_quota.limit_bytes ? (
                      <span className="tabular-nums">{relayPct}%</span>
                    ) : undefined,
                  },
                ]}
              />
            </>
          ) : (
            <h2 id="member-quota-title" className="v-card-title">
              订阅额度
            </h2>
          )}
          <Badge size="sm" tone={badgeTone} className="shrink-0">
            {badgeText}
          </Badge>
        </div>

        <div className="space-y-2.5">
          <div className="flex items-baseline justify-between gap-2">
            <div className="min-w-0">
              <p className="text-(length:--text-xs) text-text-muted">
                {remainingBytes !== null ? '本周期剩余可用' : '本周期已使用'}
              </p>
              <p className="mt-0.5 font-title text-(length:--text-2xl) font-medium leading-tight tabular-nums text-foreground">
                {remainingBytes !== null
                  ? formatBytes(remainingBytes)
                  : formatBytes(quota.used_bytes)}
              </p>
            </div>
            <span className="shrink-0 text-(length:--text-sm) font-medium tabular-nums text-text-secondary">
              {quota.limit_bytes ? `${pct}%` : '不限量'}
            </span>
          </div>

          <div className="h-2 w-full overflow-hidden rounded-full bg-(--usage-track)">
            <div
              className="h-full rounded-full motion-safe:transition-[width] motion-safe:duration-(--duration-standard)"
              style={{ width: `${barWidth}%`, background: barBackground }}
            />
          </div>

          <div className="flex items-center justify-between text-(length:--text-xs) tabular-nums text-text-secondary">
            <span>已用 {formatBytes(quota.used_bytes)}</span>
            <span>总额 {quota.limit_bytes ? formatBytes(quota.limit_bytes) : '不限量'}</span>
          </div>
        </div>

        <div className="grid grid-cols-2 gap-2.5">
          <div className="space-y-0.5 rounded-(--radius-control) border-[1px] border-border-subtle bg-background p-3">
            <p className="text-(length:--text-xs) text-text-muted">下次重置</p>
            <p className="text-(length:--text-sm) font-medium tabular-nums text-foreground">
              {resetInfo.dateText}
            </p>
            <p className="text-(length:--text-xs) tabular-nums text-text-secondary">
              {resetInfo.diffDays} 天后（每月 {quota.reset_day} 日）
            </p>
          </div>
          <div className="space-y-0.5 rounded-(--radius-control) border-[1px] border-border-subtle bg-background p-3">
            <p className="text-(length:--text-xs) text-text-muted">有效期限</p>
            <p className="text-(length:--text-sm) font-medium tabular-nums text-foreground">
              {quota.expires_at || '长期有效'}
            </p>
            <p
              className={`text-(length:--text-xs) tabular-nums ${
                expiryDays !== null && expiryDays <= 7
                  ? 'text-(--status-warning-text)'
                  : 'text-text-secondary'
              }`}
            >
              {expiryDays === null
                ? '无到期限制'
                : expiryDays > 0
                  ? `剩余 ${expiryDays} 天`
                  : '已到期'}
            </p>
          </div>
        </div>
      </div>

      {topConsumers.length > 0 ? (
        <div className="space-y-2 border-t-[1px] border-border-subtle pt-3">
          <div className="flex items-center justify-between text-(length:--text-xs)">
            <span className="text-text-muted">主要消耗分布</span>
            <span className="tabular-nums text-text-secondary">前 {topConsumers.length} 项</span>
          </div>
          <ul className="space-y-1.5">
            {topConsumers.map((svc) => {
              const used = svc.used_bytes ?? 0;
              const share =
                quota.used_bytes > 0 ? Math.max(1, Math.round((used / quota.used_bytes) * 100)) : 0;
              return (
                <li
                  key={`${svc.engine_id}:${svc.id}`}
                  className="flex items-center justify-between gap-2 text-(length:--text-xs)"
                >
                  <span className="truncate text-text-secondary">{svc.name || svc.id}</span>
                  <span className="shrink-0 font-medium tabular-nums text-foreground">
                    {formatBytes(used)}
                    {share > 0 && (
                      <span className="ml-1 font-normal text-text-muted">({share}%)</span>
                    )}
                  </span>
                </li>
              );
            })}
          </ul>
        </div>
      ) : (
        <p className="border-t-[1px] border-border-subtle pt-3 text-(length:--text-xs) text-text-muted">
          {isRelay
            ? '经独享中转入口访问时，入口与落地分别计入各自额度，互不相加。'
            : '直连已关联服务及经中转访问落地时，落地流量计入订阅额度。'}
        </p>
      )}
    </section>
  );
}
