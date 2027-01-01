import {
  ChartNoAxesColumn,
  CircleAlert,
  Cpu,
  HardDrive,
  Info,
  type LucideIcon,
  MemoryStick,
} from 'lucide-react';
import type { UseInViewOptions } from 'motion/react';
import { type ReactNode, useLayoutEffect, useState } from 'react';
import { type HistoryPoint, historyRuns } from '@/api/metric-history';
import type { MetricSummary } from '@/api/metric-summary';
import type { NodeRecord } from '@/api/nodes';
import {
  type CgroupBudget,
  currentTraffic,
  decimalPercent,
  filesystemUsagePercent,
  type TelemetrySnapshot,
  telemetryStale,
} from '@/api/telemetry';
import { billableTraffic, defaultTrafficSettings } from '@/api/traffic';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Sparkline } from '@/components/arc/sparkline/sparkline';
import { Tooltip } from '@/components/arc/tooltip/tooltip';
import { UsageMeter } from '@/components/arc/usage-meter/usage-meter';
import DailyTrafficDialog from '@/components/daily-traffic';
import InitialSkeleton from '@/components/initial-skeleton';
import { UsageBar, UsagePercent } from '@/components/usage/UsageBar';
import { formatBytes, formatQuotaBytes, quotaMeterAmount } from '@/utils/byte-units';
import { trafficTime } from '@/utils/traffic-settings';
import { usageTone } from '@/utils/usage-tone';

const overviewTimeFormat = new Intl.DateTimeFormat('zh-CN', {
  hour: '2-digit',
  minute: '2-digit',
});

// The panel reserves scroll padding for the floating dock and the device safe area.
// Share one measurement so a row revealed by a swipe starts rolling together.
function useReadingMargin(enabled: boolean) {
  const [margin, setMargin] = useState<UseInViewOptions['margin']>();
  useLayoutEffect(() => {
    if (!enabled) return;
    function measure() {
      const bottom = parseFloat(getComputedStyle(document.documentElement).scrollPaddingBottom);
      setMargin(bottom > 0 ? `0px 0px ${-Math.round(bottom)}px` : undefined);
    }
    measure();
    window.addEventListener('resize', measure);
    return () => window.removeEventListener('resize', measure);
  }, [enabled]);
  return margin;
}

function Resource({
  label,
  icon: Icon,
  color,
  percent,
  viewMargin,
  loading,
  meter,
  context,
  info,
  action,
  children,
}: {
  label: string;
  icon: LucideIcon;
  color: string;
  percent?: number;
  viewMargin?: UseInViewOptions['margin'];
  loading?: boolean;
  meter?: ReactNode;
  context?: ReactNode;
  info?: ReactNode;
  action?: ReactNode;
  children?: ReactNode;
}) {
  const pending = loading && percent === undefined && !meter;
  return (
    <section
      aria-label={label}
      aria-busy={pending || undefined}
      className="v-card flex min-w-0 flex-col gap-2 wrap-anywhere max-sm:p-3! sm:gap-4"
    >
      <div className="@container/resource flex h-6 items-center justify-between">
        <div className="flex items-center">
          <h2 className="flex items-center gap-1 text-(length:--text-sm) font-medium whitespace-nowrap max-[380px]:text-(length:--text-xs) sm:gap-2">
            <Icon
              size={18}
              aria-hidden="true"
              style={{ color }}
              className={info ? '@max-[11rem]/resource:hidden' : undefined}
            />
            {label}
          </h2>
          {info}
        </div>
        {action && <div className="-mr-2">{action}</div>}
      </div>
      {meter ?? (
        <>
          <div className="min-h-12 space-y-1 sm:min-h-15">
            {pending ? (
              <InitialSkeleton
                label={`正在读取${label}`}
                lines={context ? 1 : 2}
                className={context ? 'min-h-7 max-w-52 sm:min-h-10' : 'max-w-52'}
              />
            ) : (
              <p className="flex min-h-7 items-center text-(length:--text-2xl) font-medium text-foreground tabular-nums sm:min-h-10">
                {percent !== undefined ? (
                  <UsagePercent value={percent} animateOnView viewMargin={viewMargin} />
                ) : (
                  <>
                    <span aria-hidden="true" className="text-text-secondary">
                      --
                    </span>
                    <span className="sr-only">暂无采样</span>
                  </>
                )}
              </p>
            )}
            {context && (
              <div className="text-(length:--text-xs) leading-4 text-text-secondary tabular-nums">
                {context}
              </div>
            )}
          </div>
          {(pending || children) && (
            <div className="mt-auto flex min-h-9 min-w-0 flex-col justify-end">{children}</div>
          )}
        </>
      )}
    </section>
  );
}
function ResourceSparkline({
  points,
  metric,
  value,
}: {
  points: HistoryPoint[];
  metric: 'cpu' | 'memory';
  value?: number;
}) {
  // The sparkline can only represent a single continuous run.
  const run = historyRuns(points, metric, 60).at(-1) ?? [];
  return (
    <div className="min-w-0">
      {run.length > 1 ? (
        <Sparkline
          label={`${metric === 'cpu' ? 'CPU' : '内存'}最近 10 分钟`}
          showLabel={false}
          data={run.map((point) => point.stats[metric].sum / point.stats[metric].count)}
          labels={run.map((point) => overviewTimeFormat.format(new Date(point.at)))}
          width={280}
          height={36}
          area={false}
          tone={usageTone(value)}
          formatValue={(v) => `${v.toFixed(1)}%`}
        />
      ) : (
        // Reserve the same caption and plot space before minute history arrives.
        <div className="flex min-h-14 flex-col justify-end sm:mt-8 sm:aspect-[280/36] sm:min-h-0">
          {value !== undefined && (
            <div className="pb-2">
              <UsageBar value={value} label={metric === 'cpu' ? 'CPU 使用率' : '内存使用率'} />
            </div>
          )}
        </div>
      )}
    </div>
  );
}
type BudgetItem = {
  key: string;
  label: string;
  current: string;
  limit?: string;
  unbounded?: boolean;
  percent?: number;
};

function formatCounter(value: string) {
  return /^\d+$/.test(value) ? BigInt(value).toLocaleString('zh-CN') : value;
}

function toBudgetItem(
  key: string,
  budget: CgroupBudget | undefined,
  quantity: 'memory' | 'pids',
): BudgetItem | null {
  if (!budget) return null;
  const scope = { node: '节点', service: 'Agent 服务', group: 'Agent 控制组' }[budget.scope];
  const format = quantity === 'memory' ? formatBytes : formatCounter;
  const max = budget.max;
  return {
    key,
    label: `${scope}${quantity === 'memory' ? '内存' : ' PID'}`,
    current: format(budget.current),
    limit: max !== undefined ? format(max) : undefined,
    unbounded: max === undefined,
    percent: max !== undefined ? (decimalPercent(budget.current, max) ?? undefined) : undefined,
  };
}

export function OverviewResourceBudgets({
  telemetry,
  now,
}: {
  telemetry?: TelemetrySnapshot;
  now: number;
}) {
  const resources = telemetry?.full?.resources;
  if (!resources) return null;

  const items = [
    toBudgetItem('node-memory', resources.node_memory, 'memory'),
    toBudgetItem('memory', resources.memory, 'memory'),
    toBudgetItem('node-pids', resources.node_pids, 'pids'),
    toBudgetItem('pids', resources.pids, 'pids'),
    resources.agent_rss_bytes !== undefined
      ? {
          key: 'agent-rss',
          label: 'Agent RSS',
          current: formatBytes(resources.agent_rss_bytes),
        }
      : null,
  ].filter((item): item is BudgetItem => item !== null);

  if (items.length === 0) return null;

  const stale = telemetryStale(telemetry, 'full', now);
  const gridClass =
    items.length <= 1
      ? 'sm:grid-cols-1'
      : items.length === 2 || items.length === 4
        ? 'sm:grid-cols-2'
        : 'sm:grid-cols-2 md:grid-cols-3';

  return (
    <section
      aria-label="控制组与 Agent 资源"
      className="min-w-0 space-y-2.5 rounded-(--radius-surface) border-[1px] border-border bg-surface px-4 py-3 sm:px-4 sm:py-3.5"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-(length:--text-sm) font-medium text-foreground">控制组与 Agent 资源</h2>
        {stale && (
          <Badge tone="warning" pill>
            资源采样已过期
          </Badge>
        )}
      </div>

      <dl
        className={`divide-y-[1px] divide-border-subtle sm:grid sm:gap-2 sm:divide-y-0 ${gridClass}`}
      >
        {items.map((item) => (
          <div
            key={item.key}
            className="min-w-0 py-2 first:pt-0 last:pb-0 sm:flex sm:flex-col sm:justify-between sm:rounded-(--radius-control) sm:bg-surface-muted/45 sm:px-3 sm:py-2 sm:first:pt-2 sm:last:pb-2"
          >
            <div className="flex flex-wrap items-baseline justify-between gap-x-2.5 gap-y-0.5 sm:block">
              <dt className="text-(length:--text-xs) text-text-secondary">{item.label}</dt>
              <dd className="flex flex-wrap items-baseline justify-end gap-x-1.5 tabular-nums sm:mt-0.5 sm:justify-between">
                <span className="inline-flex flex-wrap items-baseline gap-x-1">
                  <span className="text-(length:--text-sm) font-medium text-foreground">
                    {item.current}
                  </span>
                  {item.limit && (
                    <span className="text-(length:--text-xs) text-text-secondary">
                      / {item.limit}
                    </span>
                  )}
                </span>
                {item.percent !== undefined ? (
                  <span className="hidden text-(length:--text-xs) text-text-secondary sm:inline">
                    {item.percent.toFixed(1)}%
                  </span>
                ) : item.unbounded ? (
                  <span className="text-(length:--text-xs) text-text-muted">可见层级无限额</span>
                ) : null}
              </dd>
            </div>
            {item.percent !== undefined && (
              <div className="mt-1.5 flex items-center gap-2">
                <div className="min-w-0 flex-1">
                  <UsageBar value={item.percent} label={`${item.label}使用率`} />
                </div>
                <span className="shrink-0 text-(length:--text-xs) text-text-secondary tabular-nums sm:hidden">
                  {item.percent.toFixed(1)}%
                </span>
              </div>
            )}
          </div>
        ))}
      </dl>
    </section>
  );
}

function capacity(used?: string, total?: string) {
  if (used !== undefined && total !== undefined)
    return `${formatBytes(used)} / ${formatBytes(total)}`;
  if (used !== undefined) return `已用 ${formatBytes(used)}`;
  if (total !== undefined) return `总计 ${formatBytes(total)}`;
}

export default function OverviewResources({
  node,
  now = 0,
  telemetry,
  fastSummary,
  fullSummary,
  loading,
  points = [],
}: {
  node?: Pick<NodeRecord, 'id' | 'name'>;
  now?: number;
  telemetry?: TelemetrySnapshot;
  fastSummary?: MetricSummary;
  fullSummary?: MetricSummary;
  loading?: boolean;
  points?: HistoryPoint[];
}) {
  const viewMargin = useReadingMargin(!!node);
  const fast = telemetry?.fast;
  const full = telemetry?.full;
  const cpu = fast?.errors.includes('cpu_unavailable')
    ? undefined
    : (fast?.cpu_percent ?? fastSummary?.cpu ?? undefined);
  const load = full?.errors.includes('load_unavailable') ? undefined : (full ?? fullSummary);
  const loads = [load?.load_1, load?.load_5, load?.load_15];
  const memory = fast?.errors.includes('memory_unavailable') ? undefined : (fast ?? fastSummary);
  const ram =
    decimalPercent(memory?.ram_used, memory?.ram_total) ?? fastSummary?.memory ?? undefined;
  const disk = full?.errors.includes('disk_unavailable') ? undefined : (full ?? fullSummary);
  const diskPercent = filesystemUsagePercent(disk?.disk_used, disk?.disk_available) ?? undefined;
  const traffic = currentTraffic(fast, now);
  const billing = telemetry?.settings
    ? (telemetry.settings.traffic ?? defaultTrafficSettings)
    : undefined;
  const mode = billing?.billing_mode ?? fastSummary?.traffic_billing_mode;
  const rx = traffic?.rx_bytes ?? fastSummary?.period_rx_bytes;
  const tx = traffic?.tx_bytes ?? fastSummary?.period_tx_bytes;
  const used = mode ? billableTraffic(rx, tx, mode) : undefined;
  const quotaBytes = billing?.quota_bytes ?? fastSummary?.quota_bytes;
  const quota = quotaBytes === undefined ? undefined : BigInt(quotaBytes);
  const ratio = used !== undefined && quota ? Number((used * 10000n) / quota) / 100 : undefined;
  const trafficSegments = [
    ...(mode !== 'outbound' && rx !== undefined
      ? [{ id: 'rx', label: '接收', value: Number(rx) }]
      : []),
    ...(mode !== 'inbound' && tx !== undefined
      ? [{ id: 'tx', label: '发送', value: Number(tx) }]
      : []),
  ];
  const billingLabel = mode
    ? { both: '双向计费', inbound: '仅入站计费', outbound: '仅出站计费' }[mode]
    : '尚未读取计费设置';
  const trafficDetails = [
    billingLabel,
    traffic?.month_start && billing
      ? `周期始于 ${trafficTime(traffic.month_start, billing.timezone)}（${billing.timezone}）`
      : '',
    traffic?.quality.length ? '统计存在采集异常，详见指标页' : '',
  ]
    .filter(Boolean)
    .join('，');
  const TrafficIcon = traffic?.quality.length ? CircleAlert : Info;
  return (
    <div className="grid min-w-0 grid-cols-2 gap-2 sm:gap-4 xl:grid-cols-4">
      <Resource
        label="CPU"
        icon={Cpu}
        color="var(--metric-cpu)"
        loading={loading}
        percent={cpu}
        viewMargin={viewMargin}
        context={
          loads.some((value) => value !== undefined) && (
            <span className="sm:whitespace-nowrap">
              <span className="max-[23rem]:block">负载 </span>
              <span className="sr-only">（1 / 5 / 15 分钟）</span>
              {loads.map((value) => (value === undefined ? '--' : value.toFixed(2))).join(' / ')}
            </span>
          )
        }
      >
        {(loading || cpu !== undefined || points.length > 0) && (
          <ResourceSparkline points={points} metric="cpu" value={cpu} />
        )}
      </Resource>
      <Resource
        label="内存"
        icon={MemoryStick}
        color="var(--metric-memory)"
        loading={loading}
        percent={ram}
        viewMargin={viewMargin}
        context={capacity(memory?.ram_used, memory?.ram_total)}
      >
        {(loading || ram !== undefined || points.length > 0) && (
          <ResourceSparkline points={points} metric="memory" value={ram} />
        )}
      </Resource>
      <Resource
        label="文件系统"
        icon={HardDrive}
        color="var(--text-secondary)"
        loading={loading}
        percent={diskPercent}
        viewMargin={viewMargin}
        context={capacity(disk?.disk_used, disk?.disk_total)}
      >
        {diskPercent !== undefined && (
          <div className="pb-2">
            <UsageBar value={diskPercent} label="磁盘使用率" />
          </div>
        )}
      </Resource>
      <Resource
        label="当月流量"
        action={
          node && (
            <DailyTrafficDialog
              key={node.id}
              scope="console"
              nodeId={node.id}
              name={node.name}
              live={telemetry?.daily_traffic}
            />
          )
        }
        icon={ChartNoAxesColumn}
        color={`var(--${usageTone(ratio)})`}
        loading={loading}
        context={quota ? `额度 ${formatQuotaBytes(quota)}` : quota === 0n ? '无限额度' : undefined}
        info={
          (!loading || mode) && (
            <Tooltip openOnClick content={trafficDetails}>
              <Button
                variant="ghost"
                size="sm"
                className="size-(--control-height-sm) px-0! @max-[11rem]/resource:order-first @max-[11rem]/resource:-ml-2"
                aria-label={
                  traffic?.quality.length ? '查看流量采集异常与计费信息' : '查看流量计费信息'
                }
              >
                <TrafficIcon
                  size={16}
                  aria-hidden="true"
                  className={traffic?.quality.length ? 'text-warning' : 'text-text-secondary'}
                />
              </Button>
            </Tooltip>
          )
        }
        meter={
          used !== undefined && quota !== undefined ? (
            <UsageMeter
              summary
              viewMargin={viewMargin}
              label="当月计费流量"
              segments={trafficSegments}
              limit={quota > 0n ? Number(quota) : undefined}
              formatAmount={quotaMeterAmount(quota)}
              freeLabel="剩余"
              overLabel="超出"
            />
          ) : undefined
        }
      />
    </div>
  );
}
