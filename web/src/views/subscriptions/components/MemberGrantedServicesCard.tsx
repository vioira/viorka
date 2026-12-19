import { ArrowDown, ArrowUp, ArrowUpToLine, KeyRound, Plus, Trash2 } from 'lucide-react';
import { useRef } from 'react';
import type { Session } from '@/api/auth';
import { getMemberGrantLink, type MemberDetail, type MemberGrantView } from '@/api/members';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { type DropdownItem, DropdownMenu } from '@/components/arc/dropdown-menu/dropdown-menu';
import { Tooltip } from '@/components/arc/tooltip/tooltip';
import GrantConnectionActions from '@/components/engine-connections/GrantConnectionActions';
import { endpointText } from '@/components/proxy/relay-meta';
import { formatBytes } from '@/utils/byte-units';
import {
  connectivityLabel,
  grantStatusBadge,
  serviceRefKey,
  subscriptionServiceTitle,
  unavailableReasonLabel,
} from './service-meta';

export interface MemberGrantedServicesCardProps {
  member: MemberDetail;
  session: Session;
  busy: boolean;
  onActivateSub: () => void;
  onAddService: (trigger: HTMLButtonElement) => void;
  onReorderGrant: (fromIndex: number, toIndex: number) => void;
  onRotateGrant: (grant: MemberGrantView) => void;
  onUnlinkGrant: (grant: MemberGrantView) => void;
}

export function reorderList<T>(items: readonly T[], fromIndex: number, toIndex: number): T[] {
  if (
    fromIndex === toIndex ||
    fromIndex < 0 ||
    toIndex < 0 ||
    fromIndex >= items.length ||
    toIndex >= items.length
  ) {
    return [...items];
  }
  const next = [...items];
  const [moved] = next.splice(fromIndex, 1);
  next.splice(toIndex, 0, moved);
  return next;
}

function credentialSummary(svc: MemberGrantView): string {
  if (svc.entry_type === 'relay')
    return svc.landing_name ? `中转至 ${svc.landing_name}` : 'Realm 中转';
  if (!svc.shared_users) return '服务级凭据';
  return svc.grant_version ? `共享凭据 v${svc.grant_version}` : '共享凭据';
}

export default function MemberGrantedServicesCard({
  member,
  session,
  busy,
  onActivateSub,
  onAddService,
  onReorderGrant,
  onRotateGrant,
  onUnlinkGrant,
}: MemberGrantedServicesCardProps) {
  const sub = member.subscription;
  const linkRequest = useRef<AbortController | null>(null);

  if (!sub) {
    return (
      <section aria-label="已关联代理服务" className="v-card space-y-3 py-8 text-center">
        <h3 className="text-(length:--text-sm) font-medium text-foreground">尚未开通个人订阅</h3>
        <p className="mx-auto max-w-md text-(length:--text-xs) text-text-secondary">
          开通后系统将为 {member.username} 建立专属下载入口，并可直接关联共享代理服务。
        </p>
        {!member.disabled && (
          <div className="pt-1">
            <Button
              type="button"
              loading={busy}
              className="w-full sm:w-auto"
              onClick={onActivateSub}
            >
              立即开通个人订阅
            </Button>
          </div>
        )}
      </section>
    );
  }

  const memberCanExport =
    !member.disabled && !sub.revoked && member.subscription_quota.status === 'active';
  const firstAvailable = memberCanExport && sub.services.find((s) => s.status === 'available');
  const firstAvailableKey = firstAvailable ? serviceRefKey(firstAvailable) : null;
  const showReorder = sub.services.length > 1;

  return (
    <section aria-label="已关联代理服务" className="v-card space-y-4">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0 space-y-1">
          <div className="flex flex-wrap items-center gap-2">
            <h3 className="text-(length:--text-sm) font-medium text-foreground">已关联代理服务</h3>
            <Badge size="sm" tone="neutral" className="tabular-nums">
              {sub.services.length}
            </Badge>
          </div>
          <p className="text-(length:--text-xs) text-text-secondary">
            按当前顺序导出，首个可导出的服务作为默认节点。
          </p>
        </div>
        <Button
          type="button"
          size="sm"
          disabled={busy || member.disabled}
          className="min-h-10 w-full shrink-0 sm:min-h-(--control-height-sm) sm:w-auto"
          onClick={(event) => onAddService(event.currentTarget)}
        >
          <Plus size={14} strokeWidth={1.75} aria-hidden="true" />
          添加服务
        </Button>
      </div>

      {sub.services.length === 0 ? (
        <div className="rounded-(--radius-control) border-[1px] border-dashed border-border px-4 py-8 text-center text-(length:--text-xs) text-text-secondary">
          尚未关联服务，点击“添加服务”开通授权。
        </div>
      ) : (
        <ol className="divide-y divide-border-subtle rounded-(--radius-control) border-[1px] border-border bg-background">
          {sub.services.map((svc, idx) => {
            const key = serviceRefKey(svc);
            const serviceName = subscriptionServiceTitle(svc);
            const isDefault = key === firstAvailableKey;
            const { label, tone } = grantStatusBadge(svc.status, svc.reason);
            const endpoint =
              svc.public_host && svc.public_port
                ? endpointText({ host: svc.public_host, port: svc.public_port })
                : '';
            const canExport = memberCanExport && svc.status === 'available';
            const hasMeter =
              svc.shared_users && (Boolean(svc.meter_sampled_at) || svc.used_bytes > 0);
            const showUnavailableReason = svc.status !== 'available';
            const hasNotices =
              showUnavailableReason ||
              Boolean(svc.sing_box_min_version) ||
              svc.incompatible_formats.length > 0;

            const menuItems: DropdownItem[] = [];
            if (sub.services.length > 2 && idx > 0) {
              menuItems.push({
                label: '移至首位',
                icon: <ArrowUpToLine size={15} strokeWidth={1.75} aria-hidden="true" />,
                disabled: busy,
                onSelect: () => onReorderGrant(idx, 0),
              });
            }
            if (svc.shared_users && svc.grant_version) {
              menuItems.push({
                label: '轮换凭据',
                icon: <KeyRound size={15} strokeWidth={1.75} aria-hidden="true" />,
                disabled: busy,
                onSelect: () => onRotateGrant(svc),
              });
            }
            menuItems.push({
              label: '取消关联',
              icon: <Trash2 size={15} strokeWidth={1.75} aria-hidden="true" />,
              disabled: busy,
              destructive: true,
              separatorBefore: menuItems.length > 0,
              onSelect: () => onUnlinkGrant(svc),
            });

            return (
              <li key={key} className="space-y-3 p-3.5 sm:p-4">
                {/* Identity & Status Row */}
                <div className="flex items-start justify-between gap-2.5">
                  <div className="flex min-w-0 flex-1 items-start gap-2.5">
                    <span
                      aria-hidden="true"
                      className="mt-0.5 inline-flex h-5 min-w-5 shrink-0 items-center justify-center rounded-full border-[1px] border-border bg-surface px-1 text-(length:--text-xs) font-medium tabular-nums text-text-secondary"
                    >
                      {idx + 1}
                    </span>
                    <div className="min-w-0 flex-1 space-y-1">
                      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                        <span className="wrap-anywhere text-(length:--text-sm) font-medium text-foreground">
                          {serviceName}
                        </span>
                        {isDefault && (
                          <Badge size="sm" tone="info">
                            默认节点
                          </Badge>
                        )}
                      </div>
                      <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-(length:--text-xs) text-text-secondary">
                        {svc.node_name && (
                          <span className="wrap-anywhere">
                            {[svc.node_name, svc.engine].filter(Boolean).join(' / ')}
                          </span>
                        )}
                        {endpoint && (
                          <span className="wrap-anywhere font-mono tabular-nums">{endpoint}</span>
                        )}
                      </div>
                    </div>
                  </div>
                  <Badge size="sm" dot role="status" tone={tone} className="mt-0.5 shrink-0">
                    {label}
                  </Badge>
                </div>

                {/* Credential, Metering & Compatibility Details */}
                <div className="space-y-1.5 sm:pl-7.5">
                  <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-(length:--text-xs) tabular-nums text-text-secondary">
                    {svc.engine && <span className="wrap-anywhere">{credentialSummary(svc)}</span>}
                    <span>{connectivityLabel(svc)}</span>
                    {Boolean(svc.observed_version) &&
                      svc.observed_version !== svc.grant_version && (
                        <span>节点已确认 v{svc.observed_version}</span>
                      )}
                    {hasMeter && (
                      <span>
                        已观测 {formatBytes(svc.used_bytes)}
                        {svc.meter_sampled_at &&
                          `，最近计量 ${new Date(svc.meter_sampled_at).toLocaleString()}`}
                      </span>
                    )}
                  </div>

                  {hasNotices && (
                    <div className="space-y-0.5 text-(length:--text-xs)">
                      {showUnavailableReason && (
                        <p
                          className={
                            svc.status === 'pending' || svc.reason === 'grant_meter_stale'
                              ? 'text-text-secondary'
                              : 'text-(--status-warning-text)'
                          }
                        >
                          {unavailableReasonLabel(svc.reason, svc.probe_detail)}
                        </p>
                      )}
                      {svc.sing_box_min_version && (
                        <p className="tabular-nums text-text-secondary">
                          sing-box 最低版本 {svc.sing_box_min_version}
                        </p>
                      )}
                      {svc.incompatible_formats.length > 0 && (
                        <p className="text-(--status-warning-text)">
                          不兼容格式：{svc.incompatible_formats.join('、')}
                        </p>
                      )}
                    </div>
                  )}
                </div>

                {/* Action Bar: Primary Connection Actions + Reorder & Overflow Menu */}
                <div className="sm:pl-7.5">
                  <div
                    className={`flex border-t-[1px] border-border-subtle pt-2.5 ${
                      canExport
                        ? 'flex-col gap-2 sm:flex-row sm:flex-wrap sm:items-center sm:justify-between'
                        : 'items-center justify-between gap-2 sm:justify-end'
                    }`}
                  >
                    {canExport && (
                      <div className="flex flex-wrap items-center gap-2">
                        <GrantConnectionActions
                          key={svc.grant_version}
                          name={`${member.username} / ${serviceName}`}
                          disabled={busy}
                          requestRef={linkRequest}
                          qrLabel="查看二维码"
                          qrVariant="secondary"
                          buttonClassName="min-h-10 flex-1 min-w-fit sm:min-h-(--control-height-sm) sm:flex-none"
                          loadLink={(signal) =>
                            getMemberGrantLink(
                              session,
                              member.id,
                              svc.engine_id,
                              svc.service_id,
                              signal,
                            )
                          }
                        />
                      </div>
                    )}

                    <div
                      className={`flex items-center gap-2 ${
                        canExport
                          ? 'justify-between sm:justify-end'
                          : 'w-full justify-between sm:w-auto sm:justify-end'
                      }`}
                    >
                      {showReorder && (
                        <div
                          role="group"
                          aria-label={`调整 ${serviceName} 的导出顺序`}
                          className="inline-flex items-center divide-x divide-border-subtle rounded-(--radius-control) border-[1px] border-border bg-surface"
                        >
                          <Tooltip content="上移导出顺序">
                            <button
                              type="button"
                              disabled={busy || idx === 0}
                              aria-label={`上移 ${serviceName}`}
                              onClick={() => onReorderGrant(idx, idx - 1)}
                              className="inline-flex min-h-[38px] min-w-10 items-center justify-center rounded-l-[calc(var(--radius-control)-1px)] text-text-secondary transition-colors hover:bg-surface-muted hover:text-foreground active:bg-surface-muted focus-visible:relative focus-visible:z-1 disabled:cursor-not-allowed disabled:opacity-40 sm:min-h-[34px] sm:min-w-9"
                            >
                              <ArrowUp size={15} strokeWidth={1.75} aria-hidden="true" />
                            </button>
                          </Tooltip>
                          <Tooltip content="下移导出顺序">
                            <button
                              type="button"
                              disabled={busy || idx === sub.services.length - 1}
                              aria-label={`下移 ${serviceName}`}
                              onClick={() => onReorderGrant(idx, idx + 1)}
                              className="inline-flex min-h-[38px] min-w-10 items-center justify-center rounded-r-[calc(var(--radius-control)-1px)] text-text-secondary transition-colors hover:bg-surface-muted hover:text-foreground active:bg-surface-muted focus-visible:relative focus-visible:z-1 disabled:cursor-not-allowed disabled:opacity-40 sm:min-h-[34px] sm:min-w-9"
                            >
                              <ArrowDown size={15} strokeWidth={1.75} aria-hidden="true" />
                            </button>
                          </Tooltip>
                        </div>
                      )}

                      <DropdownMenu
                        label="更多"
                        size="sm"
                        disabled={busy}
                        ariaLabel={`${serviceName} 的更多操作`}
                        className="ml-auto min-h-10 sm:ml-0 sm:min-h-(--control-height-sm)"
                        items={menuItems}
                      />
                    </div>
                  </div>
                </div>
              </li>
            );
          })}
        </ol>
      )}
    </section>
  );
}
