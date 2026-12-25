import { AlertTriangle, RefreshCw } from 'lucide-react';
import { useCallback, useMemo, useRef, useState } from 'react';
import { useLocation } from 'react-router';
import { getPortalTraffic, type ReadMemberTraffic } from '@/api/member-traffic';
import type { MemberPortal } from '@/api/members';
import { subscriptionFormats } from '@/api/subscriptions';
import AppearanceSwitch from '@/components/AppearanceSwitch';
import { Badge, type BadgeTone } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import EmptyStates from '@/components/empty-states';
import InitialSkeleton from '@/components/initial-skeleton';
import { RefreshButton } from '@/components/refresh-button';
import type { PortalFormatKey } from '@/utils/subscription-import';
import QuotaCockpitCard from './components/QuotaCockpitCard';
import ServiceDirectoryCard, {
  type ServiceDirectoryHandle,
} from './components/ServiceDirectoryCard';
import SubscriptionImportCard from './components/SubscriptionImportCard';
import {
  computeExpiryDays,
  computeNextReset,
  detectPreferredClientFormat,
  formatAccessFormatLabel,
  formatPortalTime,
  readStoredMemberFormat,
  subscriptionAvailability,
  writeStoredMemberFormat,
} from './portal-utils';
import { useMemberPortal } from './use-member-portal';

const formatLabelMap = new Map<string, string>(
  subscriptionFormats.map((item) => [item.value, item.label]),
);

function buildPortalStatus(
  data: MemberPortal,
  availability: ReturnType<typeof subscriptionAvailability>,
): {
  healthBadge: { label: string; tone: BadgeTone };
  alerts: string[];
  availableCount: number;
  totalCount: number;
} {
  const direct = data.subscription?.services ?? [];
  const relays = data.relay_routes;
  const totalCount = direct.length + relays.length;
  const { availableCount, blocked } = availability;

  const subQuota = data.subscription_quota;
  const relayQuota = data.relay_quota;
  const subPct = subQuota.limit_bytes
    ? Math.min(100, Math.round((subQuota.used_bytes / subQuota.limit_bytes) * 100))
    : 0;
  const subExpiryDays = computeExpiryDays(subQuota.expires_at, data.server_time);
  const alerts: string[] = [];

  if (data.subscription?.revoked) {
    alerts.push('当前订阅链接已被吊销，请联系管理员重新签发。');
  }
  if (subQuota.status === 'expired') {
    alerts.push('订阅额度已到期，请联系管理员续期后恢复连接。');
  } else if (subQuota.status === 'exhausted') {
    const reset = computeNextReset(subQuota.reset_day, data.server_time);
    alerts.push(`订阅流量已用尽，将于 ${reset.dateText}（${reset.diffDays} 天后）重置。`);
  } else if (subQuota.limit_bytes > 0 && subPct >= 85) {
    const reset = computeNextReset(subQuota.reset_day, data.server_time);
    alerts.push(
      `订阅流量已使用 ${subPct}%，将于 ${reset.dateText}（${reset.diffDays} 天后）重置。`,
    );
  }

  if (
    subQuota.status === 'active' &&
    subExpiryDays !== null &&
    subExpiryDays > 0 &&
    subExpiryDays <= 7
  ) {
    alerts.push(
      `订阅有效期剩余 ${subExpiryDays} 天（至 ${subQuota.expires_at}），请及时联系续期。`,
    );
  }
  if (relays.length > 0 && relayQuota.status !== 'active') {
    alerts.push(
      relayQuota.status === 'expired'
        ? '独享中转额度已到期，中转入口暂不可用，直连服务不受影响。'
        : '独享中转额度已用尽，中转入口暂不可用，直连服务不受影响。',
    );
  }
  if (totalCount > 0 && availableCount < totalCount) {
    alerts.push(`${totalCount - availableCount} 个服务节点当前无法导出。`);
  }

  let healthBadge: { label: string; tone: BadgeTone };
  if (blocked) {
    healthBadge = blocked;
  } else if (alerts.length > 0) {
    healthBadge = { label: '需要关注', tone: 'warning' };
  } else {
    healthBadge = { label: '可导出', tone: 'success' };
  }

  return { healthBadge, alerts, availableCount, totalCount };
}

export default function MemberPage() {
  const { hash } = useLocation();
  const token = /^#token=([0-9a-f]{64})$/.exec(hash)?.[1];
  return <MemberPortalView key={token} token={token} />;
}

function MemberPortalView({ token }: { token?: string }) {
  const { data, invalidLink, failed, loading, refresh, invalidate } = useMemberPortal(token);
  const readTraffic = useCallback<ReadMemberTraffic>(
    (query, signal) => getPortalTraffic(token ?? '', query, signal),
    [token],
  );
  const [storedFormat, setStoredFormat] = useState<PortalFormatKey | null>(() =>
    readStoredMemberFormat(),
  );
  const directory = useRef<ServiceDirectoryHandle>(null);

  const recommendedFormat = useMemo(() => {
    const formatUrls = data?.subscription?.format_urls;
    if (!formatUrls) return null;
    const enabled = subscriptionFormats
      .filter((fmt) => Boolean(formatUrls[fmt.value]))
      .map((fmt) => fmt.value);
    const ua = typeof navigator !== 'undefined' ? navigator.userAgent : '';
    return detectPreferredClientFormat(ua, enabled);
  }, [data]);

  const selectedFormat: PortalFormatKey =
    storedFormat !== null
      ? storedFormat === 'auto' || data?.subscription?.format_urls?.[storedFormat]
        ? storedFormat
        : (recommendedFormat ?? 'auto')
      : (recommendedFormat ?? 'auto');

  function handleSelectFormat(next: PortalFormatKey) {
    setStoredFormat(next);
    writeStoredMemberFormat(next);
  }

  const availability = data && subscriptionAvailability(data, selectedFormat, loading, failed);
  const statusSummary = data && availability && buildPortalStatus(data, availability);
  const lastAccess = data?.subscription?.last_access;
  const lastAccessFormat = lastAccess
    ? formatAccessFormatLabel(lastAccess.format, formatLabelMap)
    : '';

  return (
    <main className="mx-auto min-h-svh max-w-5xl space-y-4 px-4 pt-[max(0.75rem,env(safe-area-inset-top))] pb-[calc(1rem+env(safe-area-inset-bottom))] sm:space-y-6 sm:px-6 sm:py-8">
      <header className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-2 sm:flex sm:items-start sm:justify-between sm:gap-4">
        <div className="min-w-0 max-sm:contents sm:space-y-1.5">
          <div className="flex min-w-0 items-center gap-2">
            <img
              src="/image/viorka.svg"
              alt=""
              width={28}
              height={28}
              className="h-7 w-7 shrink-0"
            />
            <h1 className="min-w-0 wrap-anywhere font-title text-(length:--text-lg) sm:text-(length:--text-2xl) font-medium tracking-tight text-foreground">
              {data?.subscription?.name || '我的服务'}
            </h1>
          </div>

          <div className="col-span-full row-start-2 flex flex-wrap items-center gap-x-2.5 gap-y-1 text-(length:--text-xs) tabular-nums text-text-secondary empty:hidden">
            {statusSummary && (
              <Badge dot tone={statusSummary.healthBadge.tone}>
                <span className="text-foreground">{statusSummary.healthBadge.label}</span>
              </Badge>
            )}
            {invalidLink && !loading && (
              <Badge size="sm" tone="danger">
                链接不可用
              </Badge>
            )}
            {data && (
              <>
                <span className="break-all">账号 {data.username}</span>
                {statusSummary && statusSummary.totalCount > 0 && (
                  <>
                    <span className="text-text-muted" aria-hidden="true">
                      /
                    </span>
                    <span>
                      可导出服务 {statusSummary.availableCount} / {statusSummary.totalCount}
                    </span>
                  </>
                )}
                {lastAccess && (
                  <>
                    <span className="text-text-muted" aria-hidden="true">
                      /
                    </span>
                    <span>
                      最近拉取 {formatPortalTime(lastAccess.at)}
                      {lastAccessFormat ? ` (${lastAccessFormat})` : ''}
                    </span>
                  </>
                )}
              </>
            )}
          </div>
        </div>

        <div className="col-start-2 row-start-1 flex shrink-0 items-center gap-2">
          <AppearanceSwitch />
          {token && <RefreshButton label="刷新状态" loading={loading} onClick={refresh} />}
        </div>
      </header>

      {!data && loading && <InitialSkeleton label="正在读取订阅状态" lines={6} />}

      {invalidLink && !loading && (
        <section className="v-card py-6">
          <EmptyStates
            variant="not-found"
            title={token ? '订阅链接已失效或已吊销' : '缺少个人订阅访问链接'}
            description={
              token
                ? '该链接可能已被管理员轮换或停用，请联系管理员获取最新的个人订阅链接。'
                : '请直接打开管理员提供的个人订阅链接进入此页面。'
            }
          />
        </section>
      )}

      {!data && failed && !invalidLink && !loading && (
        <section className="v-card py-6">
          <EmptyStates
            variant="unknown"
            title="暂时无法读取订阅状态"
            description="请检查网络连接后重试，原有配置与节点运行不受影响。"
            action={
              <Button type="button" variant="secondary" onClick={refresh}>
                <RefreshCw size={15} strokeWidth={1.75} aria-hidden="true" />
                重新加载
              </Button>
            }
          />
        </section>
      )}

      {data && statusSummary && availability && (
        <>
          {statusSummary.alerts.length > 0 && (
            <div
              role="status"
              className={`flex flex-wrap items-center justify-between gap-3 rounded-(--radius-control) border-[1px] px-4 py-3 text-(length:--text-xs) tabular-nums ${
                statusSummary.healthBadge.tone === 'danger'
                  ? 'border-danger bg-(--danger-muted) text-(--status-negative-text)'
                  : 'border-warning bg-(--warning-muted) text-(--status-warning-text)'
              }`}
            >
              <div className="flex min-w-0 flex-1 items-start gap-3">
                <AlertTriangle
                  size={15}
                  strokeWidth={1.75}
                  className="mt-0.5 shrink-0"
                  aria-hidden="true"
                />
                <div className="space-y-0.5 leading-relaxed">
                  {statusSummary.alerts.map((message) => (
                    <p key={message} className="font-medium">
                      {message}
                    </p>
                  ))}
                </div>
              </div>
              {statusSummary.totalCount > 0 &&
                statusSummary.availableCount < statusSummary.totalCount && (
                  <Button
                    type="button"
                    size="sm"
                    variant="secondary"
                    className="shrink-0"
                    onClick={() => directory.current?.showAttentionServices()}
                  >
                    查看异常节点 ({statusSummary.totalCount - statusSummary.availableCount})
                  </Button>
                )}
            </div>
          )}

          <div className="grid min-w-0 items-stretch gap-4 sm:gap-6 lg:grid-cols-12">
            <SubscriptionImportCard
              data={data}
              availability={availability}
              recommendedFormat={recommendedFormat}
              onSelectFormat={handleSelectFormat}
            />
            <QuotaCockpitCard data={data} readTraffic={readTraffic} onAccessLost={invalidate} />
          </div>

          <ServiceDirectoryCard
            data={data}
            token={token}
            selectedFormat={selectedFormat}
            ref={directory}
          />
        </>
      )}
    </main>
  );
}
