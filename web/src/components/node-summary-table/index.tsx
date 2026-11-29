import { AlertTriangle, ArrowDown, ArrowUp, Check, Folder, Globe } from 'lucide-react';
import { type ReactNode, useId, useState } from 'react';
import { Link } from 'react-router';
import { nodeTime } from '@/api/nodes';
import type { Category } from '@/api/public-status';
import { Badge, type BadgeTone } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Tooltip } from '@/components/arc/tooltip/tooltip';
import { CardGridSkeleton, EndpointCopyButton, shouldHandleCardClick } from '@/components/card-kit';
import { CountryFlag } from '@/components/country-flag';
import EmptyStates, { type EmptyStatesProps } from '@/components/empty-states';
import { NodeOSLabel } from '@/components/node-os-icon';
import { UsageBar } from '@/components/usage/UsageBar';
import { usageColor } from '@/utils/usage-tone';

export type SummaryNodeEngine = {
  label: string;
  verificationPending?: boolean;
};

export type SummaryNodeProbe = {
  name: string;
  target: string;
  ping: number;
  loss: number;
};

export type SummaryNode = {
  id: string;
  name?: string;
  group?: Category | null;
  tags?: Category[];
  href?: string;
  region: string;
  countryCode?: string;
  os: string;
  arch?: string;
  agentVersion?: string;
  publicHost?: string;
  ipv4?: string;
  ipv6?: string;
  domain?: string;
  kind: string;
  state: string;
  uptime: string;
  uptimeSampleHint?: string;
  lastSeenShort?: string;
  cost: string;
  expiry: string;
  expiryDate: string;
  expiryTone?: 'normal' | 'warning' | 'danger';
  statusContent?: ReactNode;
  installAction?: ReactNode;
  migrationLabel?: string;
  engines?: string[];
  engineItems?: SummaryNodeEngine[];
  last_seen_at?: string;
  cpu: number | null;
  cpuCores?: number;
  load1?: number | null;
  loadSummary?: string;
  memory: number | null;
  ramUsedLabel?: string;
  ramTotalLabel?: string;
  disk?: number | null;
  diskUsedLabel?: string;
  diskTotalLabel?: string;
  traffic: number | null;
  trafficUnlimited?: boolean;
  trafficQuotaPercent?: number | null;
  trafficQuotaSummary?: string;
  trafficUploadLabel?: string;
  trafficDownloadLabel?: string;
  monthlyTrafficLabel?: string;
  tcpProbes?: SummaryNodeProbe[];
};

const NODE_STATUS_META: Record<string, { label: string; tone: BadgeTone }> = {
  online: { label: '在线', tone: 'success' },
  offline: { label: '离线', tone: 'danger' },
  pending: { label: '待注册', tone: 'warning' },
  disabled: { label: '已禁用', tone: 'neutral' },
  degraded: { label: '受限', tone: 'warning' },
};

const INNER_PANEL_RADIUS =
  'rounded-[max(8px,calc(var(--radius-surface)-0.875rem))] sm:rounded-[max(8px,calc(var(--radius-surface)-1rem))]';

function probeDotColor(probe: SummaryNodeProbe): string {
  if (probe.ping === -1 || probe.loss >= 50 || probe.ping >= 300) return 'var(--probe-critical)';
  if (probe.loss >= 20 || probe.ping >= 200) return 'var(--probe-elevated)';
  if (probe.loss >= 10 || probe.ping >= 100) return 'var(--probe-moderate)';
  return probe.ping > 50 ? 'var(--probe-good)' : 'var(--probe-excellent)';
}

function ResourceMetric({
  label,
  value,
  subtext,
  subtextTooltip,
  showSubtextRow,
}: {
  label: string;
  value?: number;
  subtext?: string;
  subtextTooltip?: string;
  showSubtextRow: boolean;
}) {
  return (
    <div className="min-w-0 space-y-1.5">
      <div className="flex items-baseline justify-between gap-1 text-(length:--text-xs)">
        <span className="shrink-0 text-text-secondary">{label}</span>
        {value !== undefined ? (
          <span className="min-w-0 truncate font-medium text-foreground tabular-nums">
            {Number(value.toFixed(1))}%
          </span>
        ) : (
          <span className="shrink-0 text-text-muted tabular-nums">
            <span aria-hidden="true">--</span>
            <span className="sr-only">无数据</span>
          </span>
        )}
      </div>
      <UsageBar value={value} />
      {showSubtextRow && (
        <div className="min-h-4 text-(length:--text-xs) leading-4 text-text-muted tabular-nums">
          {subtext ? (
            subtextTooltip ? (
              <Tooltip content={subtextTooltip} openOnClick>
                <button
                  type="button"
                  data-card-interactive="1"
                  onClick={(event) => event.stopPropagation()}
                  className="block max-w-full cursor-help truncate border-0 bg-transparent p-0 text-left text-(length:--text-xs) text-text-muted hover:text-text-secondary"
                >
                  {subtext}
                </button>
              </Tooltip>
            ) : (
              <span className="block truncate" title={subtext}>
                {subtext}
              </span>
            )
          ) : (
            <span aria-hidden="true">&nbsp;</span>
          )}
        </div>
      )}
    </div>
  );
}

function CategoryPill({
  category,
  isGroup,
  onClick,
}: {
  category: Category;
  isGroup?: boolean;
  onClick?: () => void;
}) {
  const sharedMark = category.shared ? (
    <Globe size={12} className="shrink-0 text-success" aria-hidden="true" />
  ) : null;
  const baseClass = isGroup
    ? 'inline-flex max-w-36 items-center gap-1.5 rounded-lg border-[1px] border-border bg-background px-2 py-0.5 text-(length:--text-xs) font-medium text-foreground'
    : 'inline-flex max-w-28 items-center gap-1 rounded-full border-[1px] border-border-subtle bg-surface-muted px-2 py-0.5 text-(length:--text-xs) text-text-secondary';

  if (onClick) {
    return (
      <button
        type="button"
        data-card-interactive="1"
        onClick={(event) => {
          event.stopPropagation();
          onClick();
        }}
        title={`按${isGroup ? '分组' : '标签'}“${category.name}”筛选${category.shared ? '（公开展示）' : ''}`}
        className={`${baseClass} hover:border-border-strong hover:text-foreground`}
      >
        {isGroup && <Folder size={12} className="shrink-0 text-text-muted" aria-hidden="true" />}
        <span className="truncate">{category.name}</span>
        {sharedMark}
      </button>
    );
  }

  return (
    <span
      title={category.shared ? `${category.name}（公开展示）` : category.name}
      className={baseClass}
    >
      {isGroup && <Folder size={12} className="shrink-0 text-text-muted" aria-hidden="true" />}
      <span className="truncate">{category.name}</span>
      {sharedMark}
    </span>
  );
}

function NodeCard({
  node,
  selectable,
  batchActive,
  selected,
  onToggleSelect,
  onRowClick,
  onFilterByGroup,
  onFilterByTag,
  renderCategoryEditor,
}: {
  node: SummaryNode;
  selectable: boolean;
  batchActive: boolean;
  selected: boolean;
  onToggleSelect?: (id: string) => void;
  onRowClick?: (node: SummaryNode) => void;
  onFilterByGroup?: (groupId: string) => void;
  onFilterByTag?: (tagId: string) => void;
  renderCategoryEditor?: (node: SummaryNode) => ReactNode;
}) {
  const statusInfo = NODE_STATUS_META[node.state] ?? { label: '未知', tone: 'neutral' as const };
  const displayName = node.name || node.id;
  const tags = node.tags ?? [];
  const shownTags = tags.slice(0, 2);
  const extraTags = tags.slice(2);
  const interactive = Boolean(onRowClick) || (selectable && batchActive);
  const cpuVal =
    node.cpu !== null && Number.isFinite(node.cpu) && node.cpu >= 0 ? node.cpu : undefined;
  const memVal =
    node.memory !== null && Number.isFinite(node.memory) && node.memory >= 0
      ? node.memory
      : undefined;
  const diskVal =
    node.disk != null && Number.isFinite(node.disk) && node.disk >= 0 ? node.disk : undefined;
  const group = node.group ?? null;

  const cpuSubtext = node.cpuCores
    ? `${node.cpuCores} 核`
    : node.load1 != null
      ? `负载 ${node.load1.toFixed(2)}`
      : undefined;
  const cpuTooltip =
    node.cpuCores && node.loadSummary
      ? `${node.cpuCores} 核，负载（1 / 5 / 15 分钟）${node.loadSummary}`
      : node.loadSummary
        ? `负载（1 / 5 / 15 分钟）${node.loadSummary}`
        : undefined;
  const ramSubtext = node.ramTotalLabel;
  const ramTooltip =
    node.ramUsedLabel && node.ramTotalLabel
      ? `内存已用 ${node.ramUsedLabel} / 总计 ${node.ramTotalLabel}`
      : undefined;
  const diskSubtext = node.diskTotalLabel;
  const diskTooltip =
    node.diskUsedLabel && node.diskTotalLabel
      ? `磁盘已用 ${node.diskUsedLabel} / 总计 ${node.diskTotalLabel}`
      : undefined;
  const showSubtextRow = Boolean(cpuSubtext || ramSubtext || diskSubtext);

  const hasDualStack = Boolean(node.ipv4 && node.ipv6);
  const addressDetails = [
    node.domain ? `域名 ${node.domain}` : '',
    node.ipv4 ? `IPv4 ${node.ipv4}` : '',
    node.ipv6 ? `IPv6 ${node.ipv6}` : '',
  ].filter(Boolean);
  const showAddressRow = Boolean(node.publicHost || node.agentVersion);

  const engineItems: SummaryNodeEngine[] | undefined =
    node.engineItems ??
    node.engines?.map((label) => ({
      label,
      verificationPending: label.includes('待核对'),
    }));
  const engineFullText = engineItems?.length
    ? engineItems
        .map((item) =>
          item.verificationPending && !item.label.includes('待核对')
            ? `${item.label}（待核对）`
            : item.label,
        )
        .join('，')
    : engineItems
      ? '未安装'
      : '尚未读取';
  const hasEngineVerificationPending = Boolean(
    engineItems?.some((item) => item.verificationPending),
  );

  const timeLabel =
    node.state === 'online' ? '运行' : node.state === 'pending' ? '连接' : '最后在线';
  const fullLastSeenText = node.last_seen_at ? nodeTime(node.last_seen_at) : undefined;
  const timeValue =
    node.state === 'online'
      ? node.uptime
      : node.state === 'pending'
        ? '未连接'
        : node.lastSeenShort || fullLastSeenText || node.uptime;

  const statusBadge = (
    <Badge size="sm" dot pill tone={statusInfo.tone}>
      {statusInfo.label}
    </Badge>
  );

  const probes = node.state === 'online' ? (node.tcpProbes ?? []).slice(0, 3) : [];

  return (
    <article
      data-card="node"
      data-selected={selected ? 'true' : undefined}
      data-clickable={interactive ? 'true' : undefined}
      onClick={(event) => {
        if (!interactive || !shouldHandleCardClick(event)) return;
        if (selectable && batchActive) {
          onToggleSelect?.(node.id);
        } else {
          onRowClick?.(node);
        }
      }}
      className={`group relative flex min-w-0 flex-col justify-between rounded-(--radius-surface) border-[1px] p-3.5 transition-colors sm:p-4 ${
        interactive ? 'cursor-pointer' : ''
      } ${
        selected
          ? 'border-(--table-row-selected-border) bg-(--table-row-selected)'
          : 'border-border bg-surface hover:border-border-strong hover:bg-surface-muted/30'
      }`}
    >
      <div className="space-y-3">
        {/* Header */}
        <div className="space-y-1.5">
          <div className="flex items-center gap-2">
            <div className="flex min-w-0 flex-1 items-start gap-2 sm:items-center">
              <CountryFlag code={node.countryCode} className="mt-0.5 sm:mt-0" />
              {node.href ? (
                <Link
                  to={node.href}
                  title={displayName}
                  data-card-interactive="1"
                  onClick={(event) => {
                    if (selectable && batchActive) {
                      event.preventDefault();
                      onToggleSelect?.(node.id);
                    }
                  }}
                  className="min-w-0 line-clamp-2 text-(length:--text-sm) font-medium text-foreground wrap-anywhere hover:text-accent hover:underline sm:line-clamp-none sm:truncate"
                >
                  {displayName}
                </Link>
              ) : (
                <span
                  title={displayName}
                  className="min-w-0 line-clamp-2 text-(length:--text-sm) font-medium text-foreground wrap-anywhere sm:line-clamp-none sm:truncate"
                >
                  {displayName}
                </span>
              )}
            </div>
            <div className="flex shrink-0 items-center gap-2">
              <span
                className={`inline-flex transition-transform duration-250 ease-out motion-reduce:transition-none ${
                  selectable && !selected && !batchActive
                    ? 'translate-x-7 sm:group-hover:translate-x-0 sm:has-[~button:focus-visible]:translate-x-0'
                    : ''
                }`}
              >
                {node.state === 'offline' && fullLastSeenText ? (
                  <Tooltip
                    content={<span className="tabular-nums">最后在线：{fullLastSeenText}</span>}
                  >
                    <span className="inline-flex">{statusBadge}</span>
                  </Tooltip>
                ) : (
                  statusBadge
                )}
              </span>
              {selectable && (
                <button
                  type="button"
                  role="checkbox"
                  aria-checked={selected}
                  aria-label={`选择节点 ${displayName}`}
                  data-card-interactive="1"
                  data-select-cell=""
                  onClick={(event) => {
                    event.stopPropagation();
                    onToggleSelect?.(node.id);
                  }}
                  className={`inline-flex size-5 shrink-0 items-center justify-center rounded-md border-[1px] transition-opacity duration-250 ease-out motion-reduce:transition-none ${
                    selected
                      ? 'border-accent bg-accent text-accent-foreground'
                      : batchActive
                        ? 'border-border-strong bg-background'
                        : 'invisible pointer-events-none border-border-strong bg-background opacity-0 sm:visible sm:group-hover:pointer-events-auto sm:group-hover:opacity-100 sm:focus-visible:pointer-events-auto sm:focus-visible:opacity-100'
                  }`}
                >
                  {selected && <Check size={13} strokeWidth={2.25} aria-hidden="true" />}
                </button>
              )}
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-(length:--text-xs) text-text-secondary sm:gap-x-2.5 sm:gap-y-0.5">
            <span className="min-w-0 break-words">{node.region}</span>
            <span>{node.kind}</span>
            <NodeOSLabel os={node.os} compact />
            {node.arch && <span className="text-text-muted">{node.arch}</span>}
          </div>

          {/* Host address & Agent version */}
          {showAddressRow && (
            <div className="flex items-center justify-between gap-2 text-(length:--text-xs)">
              <div className="flex min-w-0 flex-1 items-center gap-1">
                {node.publicHost ? (
                  <>
                    <span
                      className="min-w-0 truncate font-mono text-text-secondary tabular-nums"
                      title={addressDetails.join('，') || node.publicHost}
                    >
                      {node.publicHost}
                    </span>
                    <EndpointCopyButton
                      value={node.publicHost}
                      label="节点地址"
                      ariaLabel={`复制 ${displayName} 的节点地址`}
                    />
                    {addressDetails.length > 1 && (
                      <Tooltip
                        openOnClick
                        content={
                          <ul className="space-y-0.5 font-mono text-(length:--text-xs) tabular-nums">
                            {addressDetails.map((line) => (
                              <li key={line}>{line}</li>
                            ))}
                          </ul>
                        }
                      >
                        <button
                          type="button"
                          data-card-interactive="1"
                          onClick={(event) => event.stopPropagation()}
                          className="shrink-0 rounded-md border-[1px] border-border-subtle bg-surface-muted px-1.5 py-0.5 text-(length:--text-xs) leading-none text-text-secondary hover:border-border-strong hover:text-foreground"
                        >
                          {hasDualStack ? '双栈' : node.ipv4 ? 'IPv4' : 'IPv6'}
                        </button>
                      </Tooltip>
                    )}
                  </>
                ) : (
                  <span className="text-text-muted">公网地址待上报</span>
                )}
              </div>
              {node.agentVersion && (
                <span
                  className="shrink-0 text-text-muted tabular-nums"
                  title={`Agent 版本 v${node.agentVersion}`}
                >
                  v{node.agentVersion}
                </span>
              )}
            </div>
          )}
        </div>

        {/* Migration warning */}
        {node.migrationLabel && (
          <div
            className={`flex items-center gap-1.5 ${INNER_PANEL_RADIUS} bg-(--warning-muted) px-2.5 py-1.5 text-(length:--text-xs) text-(--status-warning-text)`}
          >
            <AlertTriangle size={14} strokeWidth={1.75} className="shrink-0" aria-hidden="true" />
            <span className="wrap-anywhere">{node.migrationLabel}</span>
          </div>
        )}

        {/* Primary Telemetry Zone */}
        {node.state === 'pending' ? (
          <div
            className={`flex flex-wrap items-center justify-between gap-2 ${INNER_PANEL_RADIUS} border-[1px] border-border-subtle bg-surface-muted/50 p-3`}
          >
            <span className="text-(length:--text-xs) text-text-secondary">等待 Agent 注册接入</span>
            {node.installAction}
          </div>
        ) : (
          <div
            className={`overflow-hidden ${INNER_PANEL_RADIUS} border-[1px] border-border-subtle bg-surface-muted/50`}
          >
            <div className="grid grid-cols-3 gap-2 p-2.5 sm:gap-3 sm:p-3">
              <ResourceMetric
                label="CPU"
                value={cpuVal}
                subtext={cpuSubtext}
                subtextTooltip={cpuTooltip}
                showSubtextRow={showSubtextRow}
              />
              <ResourceMetric
                label="内存"
                value={memVal}
                subtext={ramSubtext}
                subtextTooltip={ramTooltip}
                showSubtextRow={showSubtextRow}
              />
              <ResourceMetric
                label="磁盘"
                value={diskVal}
                subtext={diskSubtext}
                subtextTooltip={diskTooltip}
                showSubtextRow={showSubtextRow}
              />
            </div>

            {/* Traffic strip */}
            <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 border-t-[1px] border-border-subtle px-2.5 py-2 text-(length:--text-xs) tabular-nums sm:px-3">
              <div className="flex min-w-0 flex-wrap items-center gap-x-2.5 gap-y-0.5">
                <span className="shrink-0 text-text-muted">今日</span>
                {node.traffic !== null ? (
                  <>
                    <span className="inline-flex items-center gap-1 text-foreground">
                      <ArrowUp
                        size={12}
                        strokeWidth={2}
                        className="shrink-0 text-(--traffic-upload)"
                        aria-hidden="true"
                      />
                      <span className="sr-only">上行</span>
                      <span>{node.trafficUploadLabel}</span>
                    </span>
                    <span className="inline-flex items-center gap-1 text-text-secondary">
                      <ArrowDown
                        size={12}
                        strokeWidth={2}
                        className="shrink-0 text-(--traffic-download)"
                        aria-hidden="true"
                      />
                      <span className="sr-only">下行</span>
                      <span>{node.trafficDownloadLabel}</span>
                    </span>
                  </>
                ) : (
                  <span className="text-text-muted">暂无数据</span>
                )}
              </div>

              <div className="shrink-0">
                {node.trafficUnlimited ? (
                  <Tooltip
                    content={
                      node.monthlyTrafficLabel
                        ? `无限流量，本月已用 ${node.monthlyTrafficLabel}`
                        : '无限流量'
                    }
                    openOnClick
                  >
                    <button
                      type="button"
                      data-card-interactive="1"
                      onClick={(event) => event.stopPropagation()}
                      className="cursor-help border-0 bg-transparent p-0 text-(length:--text-xs) text-text-muted hover:text-text-secondary"
                    >
                      {node.monthlyTrafficLabel ? `本月 ${node.monthlyTrafficLabel}` : '♾️'}
                    </button>
                  </Tooltip>
                ) : node.trafficQuotaPercent != null ? (
                  node.trafficQuotaSummary ? (
                    <Tooltip content={node.trafficQuotaSummary} openOnClick>
                      <button
                        type="button"
                        data-card-interactive="1"
                        onClick={(event) => event.stopPropagation()}
                        className="cursor-help border-0 bg-transparent p-0 text-(length:--text-xs) font-medium tabular-nums"
                        style={{ color: usageColor(node.trafficQuotaPercent) }}
                      >
                        <span className="sr-only">计费流量占配额 </span>
                        配额 {node.trafficQuotaPercent}%
                      </button>
                    </Tooltip>
                  ) : (
                    <span
                      className="font-medium tabular-nums"
                      style={{ color: usageColor(node.trafficQuotaPercent) }}
                    >
                      <span className="sr-only">计费流量占配额 </span>
                      配额 {node.trafficQuotaPercent}%
                    </span>
                  )
                ) : node.monthlyTrafficLabel ? (
                  <span className="text-text-muted">本月 {node.monthlyTrafficLabel}</span>
                ) : null}
              </div>
            </div>

            {/* Optional TCP probe quality strip */}
            {probes.length === 1 ? (
              <div
                role="group"
                aria-label="TCP 探测"
                className="border-t-[1px] border-border-subtle px-2.5 py-2 text-(length:--text-xs) tabular-nums sm:px-3"
              >
                {(() => {
                  const probe = probes[0];
                  const unreachable = probe.ping === -1;
                  const hasLoss = !unreachable && probe.loss > 0;
                  const lossText = `${Number(probe.loss.toFixed(1))}%`;
                  const tooltip = `${probe.name}（${probe.target}）：${
                    unreachable ? '不可达' : `${probe.ping.toFixed(1)} ms`
                  }，丢包 ${lossText}`;
                  return (
                    <Tooltip content={tooltip} openOnClick>
                      <button
                        type="button"
                        data-card-interactive="1"
                        onClick={(event) => event.stopPropagation()}
                        className="flex w-full min-w-0 cursor-help items-center justify-between gap-2 border-0 bg-transparent p-0 text-left text-(length:--text-xs)"
                      >
                        <span className="flex min-w-0 items-center gap-1.5">
                          <span className="shrink-0 text-text-muted">探测</span>
                          <span
                            className="size-1.5 shrink-0 rounded-full"
                            style={{ backgroundColor: probeDotColor(probe) }}
                            aria-hidden="true"
                          />
                          <span className="truncate text-text-secondary">{probe.name}</span>
                        </span>
                        <span className="flex shrink-0 items-baseline gap-1.5">
                          <span
                            className={`font-medium ${unreachable ? 'text-danger' : 'text-foreground'}`}
                          >
                            {unreachable ? '超时' : `${Math.round(probe.ping)} ms`}
                          </span>
                          {hasLoss && (
                            <span className={probe.loss >= 20 ? 'text-danger' : 'text-warning'}>
                              丢包 {lossText}
                            </span>
                          )}
                        </span>
                      </button>
                    </Tooltip>
                  );
                })()}
              </div>
            ) : probes.length > 1 ? (
              <div
                role="group"
                aria-label="TCP 探测"
                className={`grid border-t-[1px] border-border-subtle px-2.5 py-2 text-(length:--text-xs) tabular-nums sm:px-3 ${
                  probes.length === 2 ? 'grid-cols-2 gap-2 sm:gap-3' : 'grid-cols-3 gap-2 sm:gap-3'
                }`}
              >
                {probes.map((probe) => {
                  const unreachable = probe.ping === -1;
                  const hasLoss = !unreachable && probe.loss > 0;
                  const lossText = `${Number(probe.loss.toFixed(1))}%`;
                  const tooltip = `${probe.name}（${probe.target}）：${
                    unreachable ? '不可达' : `${probe.ping.toFixed(1)} ms`
                  }，丢包 ${lossText}`;
                  return (
                    <Tooltip key={probe.target} content={tooltip} openOnClick>
                      <button
                        type="button"
                        data-card-interactive="1"
                        onClick={(event) => event.stopPropagation()}
                        className="flex w-full min-w-0 cursor-help flex-col items-start gap-0.5 border-0 bg-transparent p-0 text-left text-(length:--text-xs)"
                      >
                        <span className="flex w-full min-w-0 items-center gap-1.5">
                          <span
                            className="size-1.5 shrink-0 rounded-full"
                            style={{ backgroundColor: probeDotColor(probe) }}
                            aria-hidden="true"
                          />
                          <span className="min-w-0 truncate text-text-secondary">{probe.name}</span>
                        </span>
                        <span className="flex flex-wrap items-baseline gap-x-1.5 pl-3">
                          <span
                            className={`font-medium ${unreachable ? 'text-danger' : 'text-foreground'}`}
                          >
                            {unreachable ? '超时' : `${Math.round(probe.ping)} ms`}
                          </span>
                          {hasLoss && (
                            <span className={probe.loss >= 20 ? 'text-danger' : 'text-warning'}>
                              <span className="sr-only">丢包 </span>
                              {lossText}
                            </span>
                          )}
                        </span>
                      </button>
                    </Tooltip>
                  );
                })}
              </div>
            ) : null}
          </div>
        )}

        {/* Meta */}
        <dl className="grid grid-cols-2 gap-x-3 gap-y-2 text-(length:--text-xs) sm:grid-cols-[minmax(0,1fr)_auto] sm:gap-x-4 sm:gap-y-1.5">
          <div
            className="flex min-w-0 flex-col gap-0.5 sm:flex-row sm:items-baseline sm:gap-1.5"
            title={`引擎：${engineFullText}`}
          >
            <dt className="shrink-0 text-text-muted">引擎</dt>
            <dd
              className={`min-w-0 truncate ${
                engineItems?.length
                  ? hasEngineVerificationPending
                    ? 'text-warning'
                    : 'text-foreground'
                  : 'text-text-muted'
              }`}
            >
              {engineFullText}
            </dd>
          </div>

          <div className="flex min-w-0 flex-col gap-0.5 tabular-nums sm:flex-row sm:items-baseline sm:justify-end sm:gap-1.5">
            <dt className="shrink-0 text-text-muted">{timeLabel}</dt>
            <dd className="min-w-0 truncate">
              {node.state === 'online' && node.uptimeSampleHint ? (
                <Tooltip content={node.uptimeSampleHint} openOnClick>
                  <button
                    type="button"
                    data-card-interactive="1"
                    onClick={(event) => event.stopPropagation()}
                    className="max-w-full cursor-help truncate border-0 bg-transparent p-0 text-left text-(length:--text-xs) text-text-secondary underline decoration-dotted underline-offset-4"
                  >
                    {timeValue}
                  </button>
                </Tooltip>
              ) : node.state !== 'online' && node.state !== 'pending' && fullLastSeenText ? (
                <Tooltip
                  content={<span className="tabular-nums">最后在线：{fullLastSeenText}</span>}
                  openOnClick
                >
                  <button
                    type="button"
                    data-card-interactive="1"
                    onClick={(event) => event.stopPropagation()}
                    className="max-w-full cursor-help truncate border-0 bg-transparent p-0 text-left text-(length:--text-xs) text-text-secondary hover:text-foreground"
                  >
                    {timeValue}
                  </button>
                </Tooltip>
              ) : (
                <span className="text-text-secondary">{timeValue}</span>
              )}
            </dd>
          </div>

          <div className="flex min-w-0 flex-col gap-0.5 tabular-nums sm:flex-row sm:items-baseline sm:gap-1.5">
            <dt className="shrink-0 text-text-muted">费用</dt>
            <dd className="min-w-0 truncate text-text-secondary">{node.cost}</dd>
          </div>

          <div className="flex min-w-0 flex-col gap-0.5 tabular-nums sm:flex-row sm:items-baseline sm:justify-end sm:gap-1.5">
            <dt className="shrink-0 text-text-muted">到期</dt>
            <dd className="min-w-0 truncate">
              {node.expiry && node.expiry !== node.expiryDate ? (
                <Tooltip content={<span className="tabular-nums">{node.expiry}</span>} openOnClick>
                  <button
                    type="button"
                    data-card-interactive="1"
                    onClick={(event) => event.stopPropagation()}
                    className={`max-w-full cursor-help truncate border-0 bg-transparent p-0 text-left text-(length:--text-xs) tabular-nums ${
                      node.expiryTone === 'danger'
                        ? 'font-medium text-danger'
                        : node.expiryTone === 'warning'
                          ? 'font-medium text-warning'
                          : 'text-text-secondary hover:text-foreground'
                    }`}
                  >
                    {node.expiryDate}
                  </button>
                </Tooltip>
              ) : (
                <span
                  title={node.expiry}
                  className={
                    node.expiryTone === 'danger'
                      ? 'font-medium text-danger'
                      : node.expiryTone === 'warning'
                        ? 'font-medium text-warning'
                        : 'text-text-secondary'
                  }
                >
                  {node.expiryDate}
                </span>
              )}
            </dd>
          </div>
        </dl>
      </div>

      {/* Footer Categories */}
      <div
        role="group"
        aria-label="分组与标签"
        className="mt-3 flex items-center justify-between gap-2 border-t-[1px] border-border-subtle pt-2.5"
      >
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1.5">
          {group ? (
            <CategoryPill
              category={group}
              isGroup
              onClick={onFilterByGroup ? () => onFilterByGroup(group.id) : undefined}
            />
          ) : (
            <span className="text-(length:--text-xs) text-text-muted">未分组</span>
          )}
          {shownTags.map((tag) => (
            <CategoryPill
              key={tag.id}
              category={tag}
              onClick={onFilterByTag ? () => onFilterByTag(tag.id) : undefined}
            />
          ))}
          {extraTags.length > 0 && (
            <Tooltip
              openOnClick
              content={
                <ul>
                  {extraTags.map((tag) => (
                    <li key={tag.id} className="wrap-anywhere">
                      {tag.name}
                      {tag.shared ? '（公开）' : ''}
                    </li>
                  ))}
                </ul>
              }
            >
              <button
                type="button"
                data-card-interactive="1"
                onClick={(event) => event.stopPropagation()}
                aria-label={`其余 ${extraTags.length} 个标签：${extraTags.map((t) => t.name).join('、')}`}
                className="rounded-full border-[1px] border-border-subtle bg-surface-muted px-2 py-0.5 text-(length:--text-xs) text-text-secondary tabular-nums hover:border-border-strong hover:text-foreground"
              >
                +{extraTags.length}
              </button>
            </Tooltip>
          )}
        </div>
        {renderCategoryEditor ? (
          <div className="shrink-0" data-card-interactive="1">
            {renderCategoryEditor(node)}
          </div>
        ) : null}
      </div>
    </article>
  );
}

export default function NodeSummaryTable({
  nodes,
  showAll = false,
  framed = true,
  plain = false,
  loading = false,
  loaded = true,
  emptyState,
  caption = '节点资源与运行状态',
  emptyMessage = '暂无节点，请先注册 Agent',
  selectable = false,
  batchMode = false,
  selectedKeys,
  onSelectionChange,
  onRowClick,
  onFilterByGroup,
  onFilterByTag,
  renderCategoryEditor,
  headerAction,
}: {
  nodes: SummaryNode[];
  showAll?: boolean;
  framed?: boolean;
  plain?: boolean;
  loading?: boolean;
  loaded?: boolean;
  emptyState?: Omit<EmptyStatesProps, 'title'>;
  caption?: string;
  emptyMessage?: string;
  selectable?: boolean;
  batchMode?: boolean;
  selectedKeys?: string[];
  onSelectionChange?: (keys: string[]) => void;
  onRowClick?: (node: SummaryNode) => void;
  onFilterByGroup?: (groupId: string) => void;
  onFilterByTag?: (tagId: string) => void;
  renderCategoryEditor?: (node: SummaryNode) => ReactNode;
  headerAction?: ReactNode;
}) {
  const id = useId();
  const [expanded, setExpanded] = useState(false);
  const visibleNodes = showAll || expanded ? nodes : nodes.slice(0, 5);
  const selectedSet = new Set(selectedKeys ?? []);
  const batchActive = batchMode || selectedSet.size > 0;

  function toggleSelect(nodeId: string) {
    if (!onSelectionChange) return;
    const next = selectedSet.has(nodeId)
      ? (selectedKeys ?? []).filter((key) => key !== nodeId)
      : [...(selectedKeys ?? []), nodeId];
    onSelectionChange(next);
  }

  let content: ReactNode;
  if (!loaded && loading) {
    content = <CardGridSkeleton count={showAll ? 6 : 3} cols="3col" label={`正在读取${caption}`} />;
  } else if (!loaded) {
    content = (
      <div className={plain ? '' : 'v-card'}>
        <EmptyStates headingLevel={3} compact variant="unknown" title="节点尚未读取" />
      </div>
    );
  } else if (visibleNodes.length === 0) {
    content = (
      <div className={plain ? '' : 'v-card'}>
        <EmptyStates headingLevel={3} compact title={emptyMessage} {...emptyState} />
      </div>
    );
  } else {
    content = (
      <div id={id} className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
        {visibleNodes.map((node) => (
          <NodeCard
            key={node.id}
            node={node}
            selectable={selectable}
            batchActive={batchActive}
            selected={selectedSet.has(node.id)}
            onToggleSelect={toggleSelect}
            onRowClick={onRowClick}
            onFilterByGroup={onFilterByGroup}
            onFilterByTag={onFilterByTag}
            renderCategoryEditor={renderCategoryEditor}
          />
        ))}
      </div>
    );
  }

  if (plain) return content;

  if (!framed) {
    return (
      <section aria-label={caption} className="min-w-0 space-y-3">
        {content}
      </section>
    );
  }

  return (
    <section aria-labelledby={`${id}-heading`} className="min-w-0 space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 id={`${id}-heading`} className="text-(length:--text-base) font-medium text-foreground">
          节点
        </h2>
        <div className="flex items-center gap-2">
          {!showAll && nodes.length > 5 && (
            <Button
              variant="ghost"
              size="sm"
              onClick={() => setExpanded(!expanded)}
              aria-expanded={expanded}
              aria-controls={id}
            >
              {expanded ? '收起节点' : `查看全部 ${nodes.length} 台`}
            </Button>
          )}
          {headerAction}
        </div>
      </div>
      {content}
    </section>
  );
}
