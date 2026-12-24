import { useState } from 'react';
import type { ReadMemberTraffic } from '@/api/member-traffic';
import type { MemberPortal, UserQuota } from '@/api/members';
import { Badge, type BadgeTone } from '@/components/arc/badge/badge';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import { quotaStatus } from '@/components/member-quota-fields';
import MemberQuotaMeter from '@/components/member-quota-meter';
import MemberTrafficDialog from '@/components/member-traffic';
import { formatBytes } from '@/utils/byte-units';
import { computeExpiryDays, computeNextReset } from '../portal-utils';

export interface QuotaCockpitCardProps {
  data: MemberPortal;
  readTraffic: ReadMemberTraffic;
  onAccessLost: () => void;
}

function quotaPercent(quota: UserQuota): number {
  if (!quota.limit_bytes) return 0;
  return Math.min(100, Math.round((quota.used_bytes / quota.limit_bytes) * 100));
}

export default function QuotaCockpitCard({
  data,
  readTraffic,
  onAccessLost,
}: QuotaCockpitCardProps) {
  const hasRelays = data.relay_routes.length > 0;
  const [selectedTab, setSelectedTab] = useState<'subscription' | 'relay'>('subscription');
  const activeTab = hasRelays ? selectedTab : 'subscription';
  const isRelay = activeTab === 'relay';
  const quota = isRelay ? data.relay_quota : data.subscription_quota;

  const subPct = quotaPercent(data.subscription_quota);
  const relayPct = quotaPercent(data.relay_quota);
  const pct = isRelay ? relayPct : subPct;
  const resetInfo = computeNextReset(quota.reset_day, data.server_time);
  const expiryDays = computeExpiryDays(quota.expires_at, data.server_time);

  const badgeTone: BadgeTone =
    quota.status !== 'active' ? 'danger' : pct >= 85 ? 'warning' : 'success';
  const badgeText = quota.status === 'active' && pct >= 85 ? '余量预警' : quotaStatus[quota.status];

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

        <MemberQuotaMeter quota={quota} label={isRelay ? '独享中转额度' : '订阅额度'} />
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
        <MemberTrafficDialog
          name={data.username}
          initialKind={activeTab}
          read={readTraffic}
          onAccessLost={onAccessLost}
        />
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
