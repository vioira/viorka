import { Check, Clock, Copy, Cpu, Folder, Globe, Timer } from 'lucide-react';
import {
  type NodeRecord,
  nodeEngineLabel,
  nodeKind,
  nodeRegion,
  nodeState,
  nodeTime,
  originMigrationLabels,
} from '@/api/nodes';
import { telemetryReceivedAt, telemetryStale } from '@/api/telemetry';
import { Badge, type BadgeTone } from '@/components/arc/badge/badge';
import { useCopyFeedback } from '@/components/arc/lib/use-copy-feedback';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/arc/popover/popover';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { Tooltip } from '@/components/arc/tooltip/tooltip';
import { CountryFlag } from '@/components/country-flag';
import { NodeClockSkew } from '@/components/node-clock-skew';
import { NodeOSLabel } from '@/components/node-os-icon';
import { RefreshButton } from '@/components/refresh-button';
import { nodeUptimeParts } from '@/utils/node-assets';

const timeFormat = new Intl.DateTimeFormat('zh-CN', {
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hourCycle: 'h23',
});

function statusTone(state: string): BadgeTone {
  if (state === 'online') return 'success';
  if (state === 'offline') return 'danger';
  if (state === 'pending') return 'warning';
  return 'neutral';
}

export default function OverviewIdentity({
  node,
  now,
  loading,
  summaryReceivedAt,
  refreshing,
  onRefresh,
}: {
  node: NodeRecord;
  now: number;
  loading?: boolean;
  summaryReceivedAt?: string;
  refreshing: boolean;
  onRefresh: () => void;
}) {
  const { toast } = useToastStack();
  const { state: copyState, activeKey, copy } = useCopyFeedback();

  const telemetry = node.monitoring?.telemetry;
  const control = node.monitoring?.telemetry_control;
  const fastSampledAt = telemetry?.fast?.sampled_at;
  const fullSampledAt = telemetry?.full?.sampled_at;
  const fastReceivedAt = telemetryReceivedAt(telemetry, 'fast');
  const fullReceivedAt = telemetryReceivedAt(telemetry, 'full');
  const receivedAt = fastSampledAt ? fastReceivedAt : fullReceivedAt;
  const fastStale =
    node.state !== 'online' || !telemetry || telemetryStale(telemetry, 'fast', now, control);
  const fullStale =
    node.state !== 'online' || !telemetry || telemetryStale(telemetry, 'full', now, control);

  const region = node.location?.country_code ? nodeRegion(node.location) : '';
  const engineCapability = nodeEngineLabel(node);
  const uptime = nodeUptimeParts(node, now);
  const group = node.categories?.find((c) => c.kind === 'group');
  const tags = node.categories?.filter((c) => c.kind === 'tag') ?? [];

  const endpoints = [
    ...(node.inventory?.public_ipv4
      ? [
          {
            key: 'ipv4',
            shortLabel: 'IPv4',
            copyLabel: '公网 IPv4',
            value: node.inventory.public_ipv4,
          },
        ]
      : []),
    ...(node.inventory?.public_ipv6
      ? [
          {
            key: 'ipv6',
            shortLabel: 'IPv6',
            copyLabel: '公网 IPv6',
            value: node.inventory.public_ipv6,
          },
        ]
      : []),
    ...(node.domain
      ? [{ key: 'domain', shortLabel: '域名', copyLabel: '节点域名', value: node.domain }]
      : []),
  ];

  async function handleCopy(key: string, label: string, value: string) {
    const ok = await copy(value, key);
    toast({
      id: `overview-copy-${key}`,
      type: ok ? 'success' : 'error',
      title: ok ? `已复制${label}` : `未能复制${label}`,
      description: ok ? value : '请手动选择并复制该内容。',
    });
  }

  const stale = (fastSampledAt && fastStale) || (fullSampledAt && fullStale);
  const current = (fastSampledAt && !fastStale) || (fullSampledAt && !fullStale);
  let freshnessLabel = node.state === 'online' ? '等待采样' : '暂无采样';
  if (receivedAt) {
    const receipt = stale ? (current ? '部分过期，接收' : '采样已过期，接收') : '面板接收';
    freshnessLabel = `${receipt} ${timeFormat.format(new Date(receivedAt))}`;
  } else if (fastSampledAt || fullSampledAt) {
    freshnessLabel = '接收时间未知';
  } else if (summaryReceivedAt) {
    freshnessLabel = `列表快照 ${timeFormat.format(new Date(summaryReceivedAt))}`;
  } else if (loading) {
    freshnessLabel = '正在读取指标';
  }

  return (
    <section aria-label="节点状态与快捷信息" className="v-card space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2.5">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <Badge tone={statusTone(node.state)} dot pill>
            管理连接{nodeState(node.state)}
          </Badge>
          <Badge tone="neutral">{nodeKind(node.kind)}</Badge>
          {node.state === 'online' && <NodeClockSkew seconds={control?.clock_skew_seconds} />}
          {engineCapability && <Badge tone="neutral">{engineCapability}</Badge>}
          {node.origin_migration && (
            <Badge tone={node.origin_migration === 'confirmed' ? 'success' : 'warning'} pill>
              {originMigrationLabels[node.origin_migration]}
            </Badge>
          )}
        </div>

        <div className="flex shrink-0 items-center gap-2 max-sm:w-full max-sm:justify-between">
          <Popover>
            <PopoverTrigger asChild>
              <button
                type="button"
                aria-label={`查看采样时间详情，${freshnessLabel}`}
                className={`inline-flex min-h-9 cursor-pointer items-center gap-1.5 rounded-(--radius-control) px-2.5 text-(length:--text-xs) tabular-nums transition-colors duration-(--duration-fast) hover:bg-surface-muted max-sm:-ml-2.5 ${
                  receivedAt && stale
                    ? 'text-(--status-warning-text)'
                    : 'text-text-secondary hover:text-foreground'
                }`}
              >
                <Clock size={14} strokeWidth={1.75} aria-hidden="true" className="shrink-0" />
                <span>{freshnessLabel}</span>
              </button>
            </PopoverTrigger>
            <PopoverContent
              align="end"
              aria-label="采样时间详情"
              className="w-[min(19rem,calc(100vw-2rem))] space-y-2.5 text-(length:--text-xs)"
            >
              <p className="font-medium text-foreground">采样与同步时间</p>
              <dl className="divide-y-[1px] divide-border-subtle">
                {(
                  [
                    ['最后在线', nodeTime(node.last_seen_at)],
                    ...(summaryReceivedAt
                      ? ([['列表快照', nodeTime(summaryReceivedAt)]] as const)
                      : []),
                    ['面板接收快速指标', nodeTime(fastReceivedAt ?? '')],
                    ['节点快速采样', nodeTime(fastSampledAt ?? ''), fastSampledAt && fastStale],
                    ['面板接收完整指标', nodeTime(fullReceivedAt ?? '')],
                    ['节点完整采样', nodeTime(fullSampledAt ?? ''), fullSampledAt && fullStale],
                    [
                      '资产上报',
                      node.inventory?.sampled_at ? nodeTime(node.inventory.sampled_at) : '尚未上报',
                    ],
                    ...(node.inventory && !node.inventory.public_ipv6
                      ? ([['公网 IPv6', '尚未上报']] as const)
                      : []),
                  ] as const
                ).map(([label, value, expired]) => (
                  <div
                    key={label}
                    className="flex items-baseline justify-between gap-3 py-1.5 first:pt-0 last:pb-0"
                  >
                    <dt className="shrink-0 text-text-secondary">{label}</dt>
                    <dd className="text-right text-foreground tabular-nums">
                      {value}
                      {expired && (
                        <span className="ml-1.5 text-(--status-warning-text)">已过期</span>
                      )}
                    </dd>
                  </div>
                ))}
              </dl>
            </PopoverContent>
          </Popover>

          <RefreshButton label="刷新概览" size="sm" loading={refreshing} onClick={onRefresh} />
        </div>
      </div>

      <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-(length:--text-xs) text-text-secondary">
        {region && (
          <span className="inline-flex min-w-0 items-center gap-1.5 text-foreground">
            <CountryFlag code={node.location?.country_code} className="shrink-0" />
            <span className="wrap-anywhere">{region}</span>
          </span>
        )}
        <span className="inline-flex min-w-0 items-center">
          <NodeOSLabel os={node.inventory?.os_name || node.os || ''} compact />
        </span>
        {(node.arch || node.cpu_cores) && (
          <span className="inline-flex items-center gap-1.5 tabular-nums">
            <Cpu size={14} strokeWidth={1.75} aria-hidden="true" className="shrink-0" />
            <span>
              {[node.arch, node.cpu_cores ? `${node.cpu_cores} 核` : ''].filter(Boolean).join(' ')}
            </span>
          </span>
        )}
        {node.uptime_seconds !== undefined &&
          (uptime.sampleHint ? (
            <Tooltip content={uptime.sampleHint} openOnClick>
              <button
                type="button"
                className="inline-flex cursor-help items-center gap-1.5 text-(--status-warning-text) tabular-nums"
                aria-label={`系统运行时长 ${uptime.duration}，${uptime.sampleHint}`}
              >
                <Timer size={14} strokeWidth={1.75} aria-hidden="true" className="shrink-0" />
                <span>已运行 {uptime.duration}</span>
              </button>
            </Tooltip>
          ) : (
            <span className="inline-flex items-center gap-1.5 tabular-nums">
              <Timer size={14} strokeWidth={1.75} aria-hidden="true" className="shrink-0" />
              <span>已运行 {uptime.duration}</span>
            </span>
          ))}
      </div>

      <div className="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-2 border-t border-border-subtle pt-3">
        <div className="grid w-full min-w-0 grid-cols-1 gap-2 sm:flex sm:w-auto sm:flex-wrap sm:items-center">
          {endpoints.length > 0 ? (
            endpoints.map((item) => {
              const copied = copyState === 'copied' && activeKey === item.key;
              return (
                <button
                  key={item.key}
                  type="button"
                  aria-label={`复制${item.copyLabel} ${item.value}`}
                  title={`点击复制 ${item.value}`}
                  onClick={() => void handleCopy(item.key, item.copyLabel, item.value)}
                  className="flex min-h-11 min-w-0 max-w-full cursor-pointer items-center justify-between gap-2.5 rounded-(--radius-control) border border-text-muted bg-surface-muted/45 px-3 py-1.5 text-left transition-colors duration-(--duration-fast) hover:border-(--accent-strong) hover:bg-surface-muted active:bg-surface-muted sm:min-h-9"
                >
                  <span className="flex min-w-0 flex-1 items-center gap-2">
                    <span className="shrink-0 text-(length:--text-xs) text-text-secondary">
                      {item.shortLabel}
                    </span>
                    <span className="min-w-0 flex-1 truncate font-mono text-(length:--text-xs) text-foreground tabular-nums sm:max-w-[17rem]">
                      {item.value}
                    </span>
                  </span>
                  {copied ? (
                    <Check
                      size={14}
                      strokeWidth={1.75}
                      className="shrink-0 text-success"
                      aria-hidden="true"
                    />
                  ) : (
                    <Copy
                      size={14}
                      strokeWidth={1.75}
                      className="shrink-0 text-text-muted"
                      aria-hidden="true"
                    />
                  )}
                </button>
              );
            })
          ) : (
            <span className="text-(length:--text-xs) text-text-secondary">
              公网出口地址尚未上报
            </span>
          )}
        </div>

        {(group || tags.length > 0) && (
          <div className="flex min-w-0 flex-wrap items-center gap-1.5 sm:ml-auto">
            {group && (
              <span className="inline-flex min-w-0 items-center gap-1.5 wrap-anywhere rounded-full border border-border bg-surface-raised px-2.5 py-0.5 text-(length:--text-xs) font-medium text-foreground">
                <Folder
                  size={12}
                  strokeWidth={1.75}
                  aria-hidden="true"
                  className="shrink-0 text-text-secondary"
                />
                <span>{group.name}</span>
                {group.shared && (
                  <Globe
                    size={12}
                    strokeWidth={1.75}
                    className="shrink-0 text-success"
                    aria-label="在公开状态页展示"
                  />
                )}
              </span>
            )}
            {tags.map((tag) => (
              <span
                key={tag.id}
                className="inline-flex min-w-0 items-center gap-1 wrap-anywhere rounded-full border border-border bg-surface-muted px-2.5 py-0.5 text-(length:--text-xs) text-text-secondary"
              >
                <span>{tag.name}</span>
                {tag.shared && (
                  <Globe
                    size={12}
                    strokeWidth={1.75}
                    className="shrink-0 text-success"
                    aria-label="在公开状态页展示"
                  />
                )}
              </span>
            ))}
          </div>
        )}
      </div>
    </section>
  );
}
