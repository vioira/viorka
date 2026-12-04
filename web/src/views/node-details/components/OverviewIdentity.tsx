import { Check, Clock, Copy, Cpu, Folder, Globe, RefreshCw, Timer } from 'lucide-react';
import {
  type NodeRecord,
  nodeKind,
  nodeRegion,
  nodeState,
  nodeTime,
  originMigrationLabels,
} from '@/api/nodes';
import { telemetryStale } from '@/api/telemetry';
import { Badge, type BadgeTone } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { useCopyFeedback } from '@/components/arc/lib/use-copy-feedback';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/arc/popover/popover';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { Tooltip } from '@/components/arc/tooltip/tooltip';
import { CountryFlag } from '@/components/country-flag';
import { NodeOSLabel } from '@/components/node-os-icon';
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
  refreshing,
  onRefresh,
}: {
  node: NodeRecord;
  now: number;
  refreshing: boolean;
  onRefresh: () => void;
}) {
  const { toast } = useToastStack();
  const { state: copyState, activeKey, copy } = useCopyFeedback();

  const telemetry = node.monitoring?.telemetry;
  const control = node.monitoring?.telemetry_control;
  const fastSampledAt = telemetry?.fast?.sampled_at;
  const fullSampledAt = telemetry?.full?.sampled_at;
  const fastStale =
    node.state !== 'online' || !telemetry || telemetryStale(telemetry, 'fast', now, control);
  const fullStale =
    node.state !== 'online' || !telemetry || telemetryStale(telemetry, 'full', now, control);

  const region = nodeRegion(node.location);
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

  const freshnessLabel = fastSampledAt
    ? fastStale
      ? `最近采样 ${timeFormat.format(new Date(fastSampledAt))}`
      : `更新于 ${timeFormat.format(new Date(fastSampledAt))}`
    : '等待采样';

  return (
    <section aria-label="节点状态与快捷信息" className="v-card space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2.5">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <Badge tone={statusTone(node.state)} dot pill>
            管理连接{nodeState(node.state)}
          </Badge>
          <Badge tone="neutral">{nodeKind(node.kind)}</Badge>
          {node.origin_migration && (
            <Badge tone={node.origin_migration === 'confirmed' ? 'success' : 'warning'} pill>
              {originMigrationLabels[node.origin_migration]}
            </Badge>
          )}
        </div>

        <div className="flex shrink-0 items-center gap-2">
          <Popover>
            <PopoverTrigger asChild>
              <button
                type="button"
                aria-label="查看采样时间详情"
                className={`inline-flex min-h-9 cursor-pointer items-center gap-1.5 rounded-(--radius-control) px-2.5 text-(length:--text-xs) tabular-nums transition-colors duration-(--duration-fast) hover:bg-surface-muted ${
                  fastSampledAt && fastStale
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
                <div className="flex items-baseline justify-between gap-3 py-1.5 first:pt-0 last:pb-0">
                  <dt className="shrink-0 text-text-secondary">最后在线</dt>
                  <dd className="text-right text-foreground tabular-nums">
                    {nodeTime(node.last_seen_at)}
                  </dd>
                </div>
                <div className="flex items-baseline justify-between gap-3 py-1.5 first:pt-0 last:pb-0">
                  <dt className="shrink-0 text-text-secondary">快速指标</dt>
                  <dd className="text-right tabular-nums">
                    <span className="text-foreground">
                      {fastSampledAt ? nodeTime(fastSampledAt) : '尚未上报'}
                    </span>
                    {fastSampledAt && fastStale && (
                      <span className="ml-1.5 text-(--status-warning-text)">已过期</span>
                    )}
                  </dd>
                </div>
                <div className="flex items-baseline justify-between gap-3 py-1.5 first:pt-0 last:pb-0">
                  <dt className="shrink-0 text-text-secondary">完整指标</dt>
                  <dd className="text-right tabular-nums">
                    <span className="text-foreground">
                      {fullSampledAt ? nodeTime(fullSampledAt) : '尚未上报'}
                    </span>
                    {fullSampledAt && fullStale && (
                      <span className="ml-1.5 text-(--status-warning-text)">已过期</span>
                    )}
                  </dd>
                </div>
                <div className="flex items-baseline justify-between gap-3 py-1.5 first:pt-0 last:pb-0">
                  <dt className="shrink-0 text-text-secondary">资产上报</dt>
                  <dd className="text-right text-foreground tabular-nums">
                    {node.inventory?.sampled_at ? nodeTime(node.inventory.sampled_at) : '尚未上报'}
                  </dd>
                </div>
              </dl>
            </PopoverContent>
          </Popover>

          <Button
            variant="secondary"
            size="sm"
            aria-label="刷新概览"
            loading={refreshing}
            onClick={onRefresh}
          >
            <RefreshCw size={14} strokeWidth={1.75} aria-hidden="true" />
            <span className="hidden sm:inline">刷新</span>
          </Button>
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
        {uptime.sampleHint ? (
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
        )}
      </div>

      <div className="space-y-2.5 border-t border-border-subtle pt-3">
        <div className="grid grid-cols-1 gap-2 sm:flex sm:flex-wrap sm:items-center">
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
                  className="flex min-h-11 min-w-0 max-w-full cursor-pointer items-center justify-between gap-2.5 rounded-(--radius-control) border border-border bg-surface-muted/45 px-3 py-1.5 text-left transition-colors duration-(--duration-fast) hover:border-border-strong hover:bg-surface-muted active:bg-surface-muted sm:min-h-9"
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
          {node.inventory && !node.inventory.public_ipv6 && (
            <span className="px-1 text-(length:--text-xs) text-text-muted">IPv6 未上报</span>
          )}
        </div>

        {(group || tags.length > 0) && (
          <div className="flex flex-wrap items-center gap-1.5">
            {group && (
              <span className="inline-flex items-center gap-1.5 rounded-full border border-border bg-surface-raised px-2.5 py-0.5 text-(length:--text-xs) font-medium text-foreground">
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
                className="inline-flex items-center gap-1 rounded-full border border-border bg-surface-muted px-2.5 py-0.5 text-(length:--text-xs) text-text-secondary"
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
