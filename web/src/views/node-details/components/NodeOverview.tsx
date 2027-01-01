import { ArrowDown, ArrowRight, ArrowUp, Check, Copy, Pause, Play } from 'lucide-react';
import { useState } from 'react';
import { Link, useLocation } from 'react-router';
import type { MetricSummary } from '@/api/metric-summary';
import type { MetricTrend } from '@/api/metric-trends';
import { type NodeRecord, nodeTime, originMigrationLabels } from '@/api/nodes';
import { type TelemetryFast, telemetryStale } from '@/api/telemetry';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { useCopyFeedback } from '@/components/arc/lib/use-copy-feedback';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import EmptyStates from '@/components/empty-states';
import InitialSkeleton from '@/components/initial-skeleton';
import { NodeOSLabel } from '@/components/node-os-icon';
import { listReturnTarget } from '@/hooks/use-list-return';
import { formatByteRate } from '@/utils/byte-units';
import { nodeLastSeenCompact, nodeUptime } from '@/utils/node-assets';
import { formatSoftwareVersion } from '@/utils/software-version';
import { MetricPlot } from '@/views/nodes/components/MetricTrend';
import { metricCharts } from '@/views/nodes/components/metric-chart';
import TCPProbeQuality from '@/views/nodes/components/TCPProbeQuality';
import { useOverviewData } from '../use-overview-data';
import OverviewBilling from './OverviewBilling';
import OverviewEngines from './OverviewEngines';
import OverviewIdentity from './OverviewIdentity';
import OverviewResources, { OverviewResourceBudgets } from './OverviewResources';

const [networkChart] = metricCharts().filter((chart) => chart.key === 'network');

function networkRate(fast: TelemetryFast | undefined, direction: 'rx' | 'tx') {
  const key = direction === 'rx' ? 'rx_bytes_per_second' : 'tx_bytes_per_second';
  if (
    !fast ||
    fast.errors.includes('network_unavailable') ||
    fast.errors.includes('unsupported_platform') ||
    !fast.interfaces.length ||
    fast.interfaces.some(
      (item) =>
        item[key] === undefined ||
        item.quality.includes('unknown') ||
        item.quality.includes('partial'),
    )
  ) {
    return undefined;
  }
  return fast.interfaces.reduce((sum, item) => sum + (item[key] ?? 0), 0);
}

type FrozenNetworkSnapshot = {
  trend: MetricTrend;
  rx?: number;
  tx?: number;
  tcp?: string;
  udp?: string;
};

export default function NodeOverview({
  node,
  initialMetrics,
  connecting = false,
  loading = false,
  missing = false,
  admin = false,
  now,
  onRefresh,
  onSelectTab,
}: {
  node: NodeRecord | null;
  initialMetrics?: MetricSummary;
  connecting?: boolean;
  loading?: boolean;
  missing?: boolean;
  admin?: boolean;
  now: number;
  onRefresh: () => Promise<void>;
  onSelectTab: (tab: string, extra?: Record<string, string | null>) => void;
}) {
  const back = listReturnTarget(useLocation().state?.listReturn, '/nodes');
  const [refreshing, setRefreshing] = useState(false);
  const [frozenNetwork, setFrozenNetwork] = useState<FrozenNetworkSnapshot | null>(null);
  const { toast } = useToastStack();
  const { state: idCopyState, copy: copyId } = useCopyFeedback();
  const {
    history,
    engines,
    forbidden,
    loading: overviewLoading,
    refresh,
  } = useOverviewData(node?.id ?? '');

  async function handleRefresh() {
    setRefreshing(true);
    refresh();
    try {
      await onRefresh();
    } finally {
      setRefreshing(false);
    }
  }

  async function handleCopyNodeId(nodeId: string) {
    const ok = await copyId(nodeId, 'node-id');
    toast({
      id: 'overview-copy-node-id',
      type: ok ? 'success' : 'error',
      title: ok ? '已复制节点 ID' : '未能复制节点 ID',
      description: ok ? nodeId : '请手动选择并复制节点 ID。',
    });
  }

  if (missing) {
    return (
      <section className="v-card" aria-label="节点不可用">
        <EmptyStates
          headingLevel={2}
          variant="not-found"
          title="节点不存在或已被移除"
          action={
            <Link
              to={back.to}
              state={back.state}
              className="inline-flex min-h-(--control-height-md) items-center justify-center rounded-(--radius-control) border border-border bg-(--button-secondary-background) px-4 text-(length:--text-sm) font-medium text-foreground transition-colors duration-(--duration-fast) hover:bg-(--button-secondary-hover)"
            >
              返回节点列表
            </Link>
          }
        />
      </section>
    );
  }

  if (!node) {
    if (loading) {
      return (
        <div className="node-overview min-w-0 space-y-4">
          <div className="v-card min-h-65 max-[22.5rem]:min-h-73 sm:min-h-43 lg:min-h-42">
            <InitialSkeleton label="正在读取节点概览" lines={3} />
          </div>
          <OverviewResources loading />
          <div className="grid min-w-0 gap-4 lg:grid-cols-[minmax(0,1.65fr)_minmax(0,1fr)] xl:grid-cols-[minmax(0,1.85fr)_minmax(0,1fr)]">
            <div className="v-card min-h-96">
              <InitialSkeleton label="正在读取网络趋势" />
            </div>
            <div className="v-card min-h-44 self-start">
              <InitialSkeleton label="正在读取引擎状态" />
            </div>
          </div>
        </div>
      );
    }
    return (
      <section className="v-card" aria-label="节点读取状态">
        <EmptyStates
          headingLevel={2}
          variant="unknown"
          title="节点详情尚未读取"
          action={
            <Button variant="secondary" loading={refreshing} onClick={() => void handleRefresh()}>
              重新读取
            </Button>
          }
        />
      </section>
    );
  }

  const telemetry = node.monitoring?.telemetry;
  const control = node.monitoring?.telemetry_control;
  const pending = (loading && !node.monitoring) || (connecting && !telemetry);
  const summary = !node.monitoring && node.state === 'online' ? initialMetrics : undefined;
  const fastSummary = summary && now < Date.parse(summary.expires_at) ? summary : undefined;
  const fullSummary =
    summary?.full_expires_at && now < Date.parse(summary.full_expires_at) ? summary : undefined;
  const freshFast =
    node.state === 'online' && telemetry && !telemetryStale(telemetry, 'fast', now, control)
      ? telemetry.fast
      : undefined;
  const liveRx = networkRate(freshFast, 'rx');
  const liveTx = networkRate(freshFast, 'tx');
  const socketsKnown = Boolean(freshFast && !freshFast.errors.includes('sockets_unavailable'));
  const liveTcp = socketsKnown ? freshFast?.tcp_inuse : undefined;
  const liveUdp = socketsKnown ? freshFast?.udp_inuse : undefined;
  const liveNetworkTrend = node.monitoring?.metric_trends?.network;

  const displayedTrend = frozenNetwork ? frozenNetwork.trend : liveNetworkTrend;
  const displayedRx = frozenNetwork ? frozenNetwork.rx : liveRx;
  const displayedTx = frozenNetwork ? frozenNetwork.tx : liveTx;
  const displayedTcp = frozenNetwork ? frozenNetwork.tcp : liveTcp;
  const displayedUdp = frozenNetwork ? frozenNetwork.udp : liveUdp;
  const hasNetworkStats = [displayedRx, displayedTx, displayedTcp, displayedUdp].some(
    (value) => value !== undefined,
  );
  const lastSeenRelative = node.last_seen_at ? nodeLastSeenCompact(node.last_seen_at, now) : '';

  return (
    <div className="node-overview min-w-0 space-y-4">
      <OverviewIdentity
        node={node}
        now={now}
        loading={pending}
        summaryReceivedAt={(fastSummary ?? fullSummary)?.received_at}
        refreshing={overviewLoading || refreshing || loading}
        onRefresh={() => void handleRefresh()}
      />

      <OverviewResources
        node={node}
        now={now}
        loading={pending}
        fastSummary={fastSummary}
        fullSummary={fullSummary}
        telemetry={telemetry}
        points={history?.points}
      />

      <div className="grid min-w-0 items-start gap-4 lg:grid-cols-[minmax(0,1.65fr)_minmax(0,1fr)] xl:grid-cols-[minmax(0,1.85fr)_minmax(0,1fr)]">
        <div className="min-w-0 space-y-4">
          <section
            className={`v-card min-w-0 space-y-3 ${!displayedTrend && (pending || connecting) ? 'min-h-96' : ''}`}
            aria-label="网络趋势"
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-2">
                <h2 className="v-card-title">网络趋势</h2>
                {frozenNetwork && (
                  <Badge tone="warning" pill>
                    已暂停
                  </Badge>
                )}
              </div>
              <div className="flex flex-wrap items-center gap-1">
                <Button
                  variant="ghost"
                  size="sm"
                  disabled={!frozenNetwork && !liveNetworkTrend}
                  onClick={() => {
                    if (frozenNetwork) setFrozenNetwork(null);
                    else if (liveNetworkTrend) {
                      setFrozenNetwork({
                        trend: liveNetworkTrend,
                        rx: liveRx,
                        tx: liveTx,
                        tcp: liveTcp,
                        udp: liveUdp,
                      });
                    }
                  }}
                >
                  {frozenNetwork ? (
                    <Play size={14} aria-hidden="true" />
                  ) : (
                    <Pause size={14} aria-hidden="true" />
                  )}
                  {frozenNetwork ? '恢复实时' : '暂停显示'}
                </Button>
                <Button variant="ghost" size="sm" onClick={() => onSelectTab('metrics')}>
                  全部指标
                  <ArrowRight size={14} aria-hidden="true" />
                </Button>
              </div>
            </div>

            {pending ? (
              <InitialSkeleton label="正在读取网络速率" lines={1} className="max-w-64" />
            ) : hasNetworkStats ? (
              <div className="flex min-h-5 flex-wrap items-center gap-x-4 gap-y-1.5 text-(length:--text-xs) tabular-nums">
                <span className="inline-flex items-center gap-1 text-text-secondary">
                  <ArrowDown
                    size={14}
                    strokeWidth={1.75}
                    aria-hidden="true"
                    style={{ color: 'var(--metric-rx)' }}
                  />
                  <span>下行</span>
                  <span className="font-medium text-foreground">
                    {formatByteRate(displayedRx, '--')}
                  </span>
                </span>
                <span className="inline-flex items-center gap-1 text-text-secondary">
                  <ArrowUp
                    size={14}
                    strokeWidth={1.75}
                    aria-hidden="true"
                    style={{ color: 'var(--metric-tx)' }}
                  />
                  <span>上行</span>
                  <span className="font-medium text-foreground">
                    {formatByteRate(displayedTx, '--')}
                  </span>
                </span>
                {(displayedTcp !== undefined || displayedUdp !== undefined) && (
                  <span className="text-text-secondary">
                    连接{' '}
                    <span className="font-medium text-foreground">
                      TCP {displayedTcp ?? '--'} / UDP {displayedUdp ?? '--'}
                    </span>
                  </span>
                )}
              </div>
            ) : null}

            <MetricPlot
              chart={networkChart}
              loading={pending || connecting}
              mode="live"
              data={displayedTrend}
            />
          </section>

          <TCPProbeQuality
            key={node.id}
            id={node.id}
            active
            telemetry={telemetry}
            now={now}
            compact
            onDetails={() => onSelectTab('metrics')}
            onConfigure={
              admin ? () => onSelectTab('settings', { section: 'monitoring' }) : undefined
            }
          />

          <OverviewResourceBudgets telemetry={telemetry} now={now} />
        </div>

        <div className="grid min-w-0 gap-4 md:grid-cols-2 lg:grid-cols-1">
          <OverviewEngines
            node={node}
            engines={engines}
            forbidden={forbidden}
            loading={overviewLoading}
            onRefresh={refresh}
            onSelectEngines={() => onSelectTab('engines')}
            onSelectEngine={(engineName) => onSelectTab('engines', { engine: engineName })}
          />

          <OverviewBilling
            billing={node.billing}
            now={now}
            onEdit={admin ? () => onSelectTab('settings', { section: 'general' }) : undefined}
          />

          <section
            className="v-card min-w-0 space-y-3 md:col-span-2 lg:col-span-1"
            aria-label="节点档案"
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2 className="v-card-title">节点档案</h2>
              <Button variant="ghost" size="sm" onClick={() => onSelectTab('settings')}>
                节点设置
                <ArrowRight size={14} aria-hidden="true" />
              </Button>
            </div>

            <dl className="grid grid-cols-1 gap-x-6 md:grid-cols-2 lg:grid-cols-1">
              <div className="grid grid-cols-[5.5rem_minmax(0,1fr)] items-center gap-3 py-2.5 first:pt-0 sm:grid-cols-[6rem_minmax(0,1fr)]">
                <dt className="text-(length:--text-xs) text-text-secondary">节点 ID</dt>
                <dd className="flex min-w-0 items-center justify-between gap-2">
                  <span
                    className="min-w-0 truncate font-mono text-(length:--text-xs) text-foreground tabular-nums"
                    title={node.id}
                  >
                    {node.id}
                  </span>
                  <button
                    type="button"
                    aria-label="复制节点 ID"
                    title="复制节点 ID"
                    onClick={() => void handleCopyNodeId(node.id)}
                    className="inline-flex min-h-9 min-w-9 shrink-0 cursor-pointer items-center justify-center rounded-(--radius-control) text-text-muted transition-colors duration-(--duration-fast) hover:bg-surface-muted hover:text-foreground sm:min-h-7 sm:min-w-7"
                  >
                    {idCopyState === 'copied' ? (
                      <Check
                        size={14}
                        strokeWidth={1.75}
                        className="text-success"
                        aria-hidden="true"
                      />
                    ) : (
                      <Copy size={14} strokeWidth={1.75} aria-hidden="true" />
                    )}
                  </button>
                </dd>
              </div>

              <div className="grid grid-cols-[5.5rem_minmax(0,1fr)] items-baseline gap-3 border-t border-border-subtle py-2.5 sm:grid-cols-[6rem_minmax(0,1fr)] md:border-t-0 md:pt-0 lg:border-t lg:pt-2.5">
                <dt className="text-(length:--text-xs) text-text-secondary">操作系统</dt>
                <dd className="min-w-0 wrap-anywhere text-(length:--text-sm) text-foreground">
                  <NodeOSLabel os={node.inventory?.os_name || node.os || ''} />
                </dd>
              </div>

              <div className="grid grid-cols-[5.5rem_minmax(0,1fr)] items-baseline gap-3 border-t border-border-subtle py-2.5 sm:grid-cols-[6rem_minmax(0,1fr)]">
                <dt className="text-(length:--text-xs) text-text-secondary">架构与核心</dt>
                <dd className="min-w-0 wrap-anywhere text-(length:--text-sm) text-foreground tabular-nums">
                  {node.arch || '尚未上报'}
                  {node.cpu_cores ? ` / ${node.cpu_cores} 核` : ''}
                </dd>
              </div>

              <div className="grid grid-cols-[5.5rem_minmax(0,1fr)] items-baseline gap-3 border-t border-border-subtle py-2.5 sm:grid-cols-[6rem_minmax(0,1fr)]">
                <dt className="text-(length:--text-xs) text-text-secondary">运行时长</dt>
                <dd className="min-w-0 wrap-anywhere text-(length:--text-sm) text-foreground tabular-nums">
                  {nodeUptime(node, now)}
                </dd>
              </div>

              <div className="grid grid-cols-[5.5rem_minmax(0,1fr)] items-center gap-3 border-t border-border-subtle py-2.5 sm:grid-cols-[6rem_minmax(0,1fr)]">
                <dt className="text-(length:--text-xs) text-text-secondary">Agent 版本</dt>
                <dd className="flex min-w-0 flex-wrap items-center justify-between gap-2">
                  <span className="font-mono text-(length:--text-sm) text-foreground tabular-nums">
                    {formatSoftwareVersion(node.agent_version) || '尚未上报'}
                  </span>
                  <button
                    type="button"
                    onClick={() => onSelectTab('settings', { section: 'agent' })}
                    className="inline-flex min-h-10 cursor-pointer items-center gap-1 sm:min-h-8 rounded-(--radius-control) px-2 text-(length:--text-xs) text-text-secondary transition-colors duration-(--duration-fast) hover:bg-surface-muted hover:text-foreground"
                  >
                    <span>版本管理</span>
                    <ArrowRight size={12} aria-hidden="true" />
                  </button>
                </dd>
              </div>

              <div className="grid grid-cols-[5.5rem_minmax(0,1fr)] items-baseline gap-3 border-t border-border-subtle py-2.5 last:pb-0 sm:grid-cols-[6rem_minmax(0,1fr)]">
                <dt className="text-(length:--text-xs) text-text-secondary">最后在线</dt>
                <dd className="min-w-0 space-y-0.5 tabular-nums">
                  <p className="wrap-anywhere text-(length:--text-sm) text-foreground">
                    {nodeTime(node.last_seen_at)}
                  </p>
                  {lastSeenRelative && (
                    <p className="text-(length:--text-xs) text-text-secondary">
                      {lastSeenRelative}
                    </p>
                  )}
                </dd>
              </div>

              {node.origin_migration && (
                <div className="grid grid-cols-[5.5rem_minmax(0,1fr)] items-baseline gap-3 border-t border-border-subtle py-2.5 last:pb-0 sm:grid-cols-[6rem_minmax(0,1fr)]">
                  <dt className="text-(length:--text-xs) text-text-secondary">地址迁移</dt>
                  <dd className="min-w-0 wrap-anywhere text-(length:--text-sm) text-foreground">
                    {originMigrationLabels[node.origin_migration]}
                  </dd>
                </div>
              )}
            </dl>
          </section>
        </div>
      </div>
    </div>
  );
}
