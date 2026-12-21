import {
  ChartNoAxesColumn,
  CircleAlert,
  Cpu,
  HardDrive,
  Info,
  type LucideIcon,
  MemoryStick,
} from 'lucide-react';
import type { ReactNode } from 'react';
import type { HistoryPoint } from '@/api/metric-history';
import {
  type CgroupBudget,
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
import { UsageBar, UsagePercent } from '@/components/usage/UsageBar';
import { byteAmount, formatBytes } from '@/utils/byte-units';
import { usageTone } from '@/utils/usage-tone';

const overviewTimeFormat = new Intl.DateTimeFormat('zh-CN', {
  hour: '2-digit',
  minute: '2-digit',
});

function Resource({
  label,
  icon: Icon,
  color,
  value,
  context,
  info,
  action,
  children,
}: {
  label: string;
  icon: LucideIcon;
  color: string;
  value?: ReactNode;
  context?: ReactNode;
  info?: ReactNode;
  action?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section
      aria-label={label}
      className="v-card grid grid-rows-[auto_auto_1fr] gap-2 wrap-anywhere max-sm:p-3! sm:gap-4"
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
      {value !== undefined && (
        <div className="space-y-1">
          <p className="text-(length:--text-2xl) font-medium tabular-nums">{value}</p>
          <div className="min-h-4 text-(length:--text-xs) text-text-secondary tabular-nums">
            {context}
          </div>
        </div>
      )}
      <div
        className={`flex min-w-0 flex-col justify-end ${value === undefined ? 'row-span-2 sm:min-h-32' : 'sm:min-h-16'}`}
      >
        {children}
      </div>
    </section>
  );
}
function ResourceSparkline({
  points,
  metric,
  value,
}: {
  points: HistoryPoint[];
  metric: string;
  value?: number;
}) {
  // Sparkline accepts a continuous numeric series. Keep only the latest run;
  // never join missing observations or synthesize zero values.
  let end = points.length - 1;
  while (end >= 0 && !points[end].stats[metric]) end--;
  let start = end;
  while (
    start > 0 &&
    points[start - 1].stats[metric] &&
    Date.parse(points[start].at) - Date.parse(points[start - 1].at) <= 60_000
  )
    start--;
  const run = end < 0 ? [] : points.slice(start, end + 1);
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
        <p className="sm:pt-4 text-(length:--text-xs) text-text-secondary">等待连续采样</p>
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

export default function OverviewResources({
  nodeId,
  nodeName,
  telemetry,
  cpuPoints,
  memoryPoints,
}: {
  nodeId: string;
  nodeName: string;
  telemetry?: TelemetrySnapshot;
  cpuPoints: HistoryPoint[];
  memoryPoints: HistoryPoint[];
  now?: number;
}) {
  const fast = telemetry?.fast;
  const full = telemetry?.full;
  const cpu = fast?.errors.includes('cpu_unavailable') ? undefined : fast?.cpu_percent;
  const load = full?.errors.includes('load_unavailable') ? undefined : full;
  const memory = fast?.errors.includes('memory_unavailable') ? undefined : fast;
  const ram = decimalPercent(memory?.ram_used, memory?.ram_total) ?? undefined;
  const disk = full?.errors.includes('disk_unavailable') ? undefined : full;
  const diskPercent = filesystemUsagePercent(disk?.disk_used, disk?.disk_available) ?? undefined;
  const traffic = fast?.errors.includes('traffic_unavailable') ? undefined : fast?.traffic;
  const billing = telemetry?.settings
    ? (telemetry.settings.traffic ?? defaultTrafficSettings)
    : undefined;
  const used = billing
    ? billableTraffic(traffic?.rx_bytes, traffic?.tx_bytes, billing.billing_mode)
    : undefined;
  const quota = billing ? BigInt(billing.quota_bytes) : undefined;
  const ratio = used !== undefined && quota ? Number((used * 10000n) / quota) / 100 : undefined;
  const trafficSegments = [
    ...(billing?.billing_mode !== 'outbound' && traffic?.rx_bytes !== undefined
      ? [{ id: 'rx', label: '接收', value: Number(traffic.rx_bytes) }]
      : []),
    ...(billing?.billing_mode !== 'inbound' && traffic?.tx_bytes !== undefined
      ? [{ id: 'tx', label: '发送', value: Number(traffic.tx_bytes) }]
      : []),
  ];
  const billingLabel = billing
    ? { both: '双向计费', inbound: '仅入站计费', outbound: '仅出站计费' }[billing.billing_mode]
    : '计费设置未知';
  const trafficDetails = [
    billingLabel,
    traffic?.month_start
      ? `周期始于 ${new Date(traffic.month_start).toLocaleDateString('zh-CN')}`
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
        value={<UsagePercent value={cpu} />}
        context={
          <span className="sm:whitespace-nowrap">
            负载 <span className="sr-only">（1 / 5 / 15 分钟）</span>
            {[load?.load_1, load?.load_5, load?.load_15]
              .map((value) => (value === undefined ? '未知' : value.toFixed(2)))
              .join(' / ')}
          </span>
        }
      >
        <ResourceSparkline points={cpuPoints} metric="cpu" value={cpu} />
      </Resource>
      <Resource
        label="内存"
        icon={MemoryStick}
        color="var(--metric-memory)"
        value={<UsagePercent value={ram} />}
        context={`${formatBytes(memory?.ram_used)} / ${formatBytes(memory?.ram_total)}`}
      >
        <ResourceSparkline points={memoryPoints} metric="memory" value={ram} />
      </Resource>
      <Resource
        label="文件系统"
        icon={HardDrive}
        color="var(--text-secondary)"
        value={<UsagePercent value={diskPercent} />}
        context={`${formatBytes(disk?.disk_used)} / ${formatBytes(disk?.disk_total)}`}
      >
        <div className="pb-2">
          <UsageBar value={diskPercent} label="磁盘使用率" />
        </div>
      </Resource>
      <Resource
        label="当月流量"
        action={
          <DailyTrafficDialog
            key={nodeId}
            scope="console"
            nodeId={nodeId}
            name={nodeName}
            live={telemetry?.daily_traffic}
          />
        }
        icon={ChartNoAxesColumn}
        color={`var(--${usageTone(ratio)})`}
        value={used === undefined ? '未知' : undefined}
        context={
          quota !== undefined && used !== undefined && quota > 0n && used > quota ? (
            <span className="text-danger">已超出 {formatBytes((used - quota).toString())}</span>
          ) : quota ? (
            `额度 ${formatBytes(quota.toString())}`
          ) : quota === 0n ? (
            '无限额度'
          ) : (
            '额度未知'
          )
        }
        info={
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
        }
      >
        {used !== undefined && quota !== undefined ? (
          <UsageMeter
            summary
            label="当月计费流量"
            segments={trafficSegments}
            limit={quota > 0n ? Number(quota) : undefined}
            formatAmount={byteAmount}
            freeLabel="剩余"
            overLabel="超出"
          />
        ) : (
          <span className="text-(length:--text-xs) text-text-secondary">等待有效流量数据</span>
        )}
      </Resource>
    </div>
  );
}
