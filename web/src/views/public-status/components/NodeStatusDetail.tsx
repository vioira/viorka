import { ArrowUp, LockKeyhole, Pause, Play } from 'lucide-react';
import { useEffect, useMemo, useState } from 'react';
import { useLocation, useSearchParams } from 'react-router';
import type { MetricTrends } from '@/api/metric-trends';
import { nodeTime } from '@/api/nodes';
import {
  readHistory,
  type StatusHistory,
  type StatusHistoryRange,
  type StatusNode,
  type StatusPage,
  statusAccessLost,
  statusHistoryRanges,
  statusObservationRange,
} from '@/api/public-status';
import { Button } from '@/components/arc/button/button';
import { ObservationControls, type ObservationFocus } from '@/components/observation-controls';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import MetricTrend from '@/views/nodes/components/MetricTrend';
import { stamp, statusRangeLabels } from '../format';
import { useOverviewCache } from '../overview-cache';
import { statusMetricCharts } from '../status-charts';
import DetailWorkspace, { hasUsageMeter } from './DetailWorkspace';
import { detailLayout, observationToolbar } from './detail-layout';
import LiveTelemetryStrip from './LiveTelemetryStrip';
import NodeStatusDetailSkeleton from './NodeStatusDetailSkeleton';
import PublicTCPProbes from './PublicTCPProbes';

const requiresSession = (range: string) => range === '2d' || range === '7d';
const extendedOptions = [
  { value: 'live', label: '实时' },
  ...statusHistoryRanges.map((value) => ({ value, label: statusRangeLabels[value] })),
];
const publicOptions = extendedOptions.map((option) =>
  requiresSession(option.value)
    ? { ...option, disabled: true, accessory: <LockKeyhole size={12} aria-hidden="true" /> }
    : option,
);

function jumpToSection(id: string) {
  const section = document.getElementById(id);
  section?.focus({ preventScroll: true });
  section?.scrollIntoView({ block: 'start' });
}

export default function NodeStatusDetail({
  node,
  rates,
  extendedHistory = false,
  onHistoryUnauthorized,
  showBilling = true,
  snapshotState = 'ready',
  snapshotAt,
  streamState,
  now,
}: {
  node: StatusNode;
  rates: StatusPage['rates'];
  extendedHistory?: boolean;
  onHistoryUnauthorized?: () => void;
  showBilling?: boolean;
  snapshotState?: 'syncing' | 'cached' | 'ready';
  snapshotAt: string;
  streamState: 'connected' | 'disconnected' | 'disabled';
  now: number;
}) {
  const { state } = useLocation();
  const overview = useOverviewCache();
  const [params, setParams] = useSearchParams();
  const range = statusObservationRange(params.get('range'));
  const blocked = !extendedHistory && requiresSession(range);

  const live = range === 'live';
  const ready = snapshotState === 'ready';
  const [frozen, setFrozen] = useState<{
    charts: ReturnType<typeof statusMetricCharts>;
    trends: MetricTrends;
  } | null>(null);
  useEffect(() => {
    if (!live || streamState === 'disabled') setFrozen(null);
  }, [live, streamState]);

  const [retry, setRetry] = useState(0);
  const [loading, setLoading] = useState(true);
  const [focus, setFocus] = useState<ObservationFocus>('all');
  const [historyCache, setHistoryCache] = useState<{
    nodeId: string;
    byRange: Partial<Record<StatusHistoryRange, StatusHistory>>;
  }>(() => ({ nodeId: node.id, byRange: {} }));
  const [, error] = useToastFeedback('error', 'status-history');

  const cachedHistory =
    !blocked && historyCache.nodeId === node.id && range !== 'live'
      ? (historyCache.byRange[range] ?? null)
      : null;

  // Returning to a longer range must recheck the session, even on the same node.
  useEffect(() => {
    if (blocked || !requiresSession(range)) return;
    return () => {
      setHistoryCache((prev) => ({
        ...prev,
        byRange: { ...prev.byRange, [range]: undefined },
      }));
    };
  }, [range, blocked]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: retry triggers an explicit re-fetch and cancels its predecessor.
  useEffect(() => {
    if (!ready || blocked || range === 'live') return;
    if (retry === 0 && cachedHistory) {
      setLoading(false);
      return;
    }
    const controller = new AbortController();
    setLoading(true);
    readHistory(node.id, range, controller.signal)
      .then((data) => {
        if (controller.signal.aborted) return;
        setHistoryCache((prev) => ({
          nodeId: node.id,
          byRange: prev.nodeId === node.id ? { ...prev.byRange, [range]: data } : { [range]: data },
        }));
        error('');
      })
      .catch((cause) => {
        if (controller.signal.aborted) return;
        if (statusAccessLost(cause)) {
          overview?.clear();
          setHistoryCache({ nodeId: node.id, byRange: {} });
          if (cause.status === 401) onHistoryUnauthorized?.();
        }
        error(cause instanceof Error ? cause.message : '历史指标读取失败，请重试。');
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [ready, blocked, node.id, range, retry, error, overview, onHistoryUnauthorized]);

  const activeHistory = cachedHistory;
  const paused = live ? frozen : null;
  const trends = live ? (paused?.trends ?? node.metric_trends) : activeHistory?.charts;
  const currentCharts = useMemo(
    () => (ready ? statusMetricCharts(node, now) : []),
    [ready, node, now],
  );
  const charts = paused?.charts ?? currentCharts;
  const chartMap = useMemo(() => new Map(charts.map((chart) => [chart.key, chart])), [charts]);

  // Keep the live cards mounted so an open IO popover retains focus across the first snapshot.
  const telemetry = (
    <>
      {!node.online && (
        <div
          role="status"
          className="rounded-(--radius-control) border-[1px] border-warning/40 bg-surface-raised px-4 py-2.5 text-(length:--text-xs) text-text-secondary tabular-nums"
        >
          当前节点管理连接离线，以下展示最近一次有效采样与历史留存趋势
          {node.last_seen_at ? `（最后在线 ${stamp(node.last_seen_at)}）` : ''}。
        </div>
      )}
      <LiveTelemetryStrip
        node={node}
        now={now}
        cpuPoints={
          ready ? (live ? node.metric_trends : activeHistory?.charts)?.cpu?.points : undefined
        }
      />
    </>
  );

  if (!ready) {
    return (
      <div className={detailLayout}>
        {telemetry}
        {snapshotState === 'syncing' && (
          <NodeStatusDetailSkeleton
            cached={{ showBilling, showMeter: hasUsageMeter(node.fast, now) }}
          />
        )}
      </div>
    );
  }

  const handleRangeChange = (nextRange: string) => {
    const next = new URLSearchParams(params);
    next.set('range', nextRange);
    void setParams(next, { replace: true, preventScrollReset: true, state });
  };

  const historyWindowText = blocked
    ? `登录控制台后可查看近 ${statusRangeLabels[range]}的数据`
    : activeHistory
      ? `${nodeTime(activeHistory.start)} 至 ${nodeTime(activeHistory.end)}`
      : loading
        ? '正在读取历史指标…'
        : '历史指标尚未读取';

  const liveWindowText = {
    connected: '最近 10 分钟',
    disconnected: '实时推送未连接',
    disabled: '实时推送已关闭',
  }[streamState];
  const loadingTrends = !live && loading && !activeHistory;
  const networkChart = chartMap.get('network');
  const cpuChart = chartMap.get('cpu');
  const systemCharts = ['memory', 'disk', 'disk_io', 'load', 'connections', 'processes']
    .map((key) => chartMap.get(key))
    .filter((chart): chart is NonNullable<typeof chart> => Boolean(chart));

  return (
    <div className={detailLayout}>
      {telemetry}

      <nav
        aria-label="节点详情快捷导航"
        className="sticky top-[env(safe-area-inset-top)] z-20 grid grid-cols-3 border-b border-border bg-background before:pointer-events-none before:fixed before:inset-x-0 before:top-0 before:h-[env(safe-area-inset-top)] before:bg-background sm:hidden"
      >
        <Button variant="ghost" className="px-1!" onClick={() => jumpToSection('status-overview')}>
          <ArrowUp size={15} aria-hidden="true" />
          节点概览
        </Button>
        <Button variant="ghost" className="px-1!" onClick={() => jumpToSection('status-traffic')}>
          流量账期
        </Button>
        <Button
          variant="ghost"
          className="px-1!"
          onClick={() => jumpToSection('status-observation')}
        >
          数据观测
        </Button>
      </nav>

      <DetailWorkspace showBilling={showBilling} node={node} rates={rates} now={now} />

      <section
        id="status-observation"
        tabIndex={-1}
        aria-label="数据观测"
        aria-busy={!live && !blocked && loading}
        className="scroll-mt-[calc(3.5rem+env(safe-area-inset-top))] space-y-4"
      >
        <div
          className={`${observationToolbar} md:sticky max-lg:[@media(height<30rem)]:static md:top-3 md:z-20`}
        >
          <ObservationControls
            range={range}
            options={extendedHistory ? extendedOptions : publicOptions}
            onRangeChange={handleRangeChange}
            focus={focus}
            onFocusChange={setFocus}
            windowText={live ? liveWindowText : historyWindowText}
            loading={loading}
            onRefresh={() => setRetry((value) => value + 1)}
          />
        </div>

        {!blocked && focus !== 'system' && (
          <PublicTCPProbes
            node={node}
            snapshotAt={snapshotAt}
            range={range}
            history={activeHistory}
          />
        )}

        {!blocked && (
          <section aria-label="资源趋势" className="space-y-4">
            <div className="flex flex-wrap items-baseline justify-between gap-2">
              <h3 className="v-card-title">资源趋势</h3>
              {live ? (
                <Button
                  variant="ghost"
                  disabled={!paused && !node.metric_trends}
                  onClick={() => {
                    if (paused) setFrozen(null);
                    else if (node.metric_trends)
                      setFrozen({ charts: currentCharts, trends: node.metric_trends });
                  }}
                >
                  {paused ? (
                    <Play size={16} aria-hidden="true" />
                  ) : (
                    <Pause size={16} aria-hidden="true" />
                  )}
                  {paused ? '恢复实时' : '暂停显示'}
                </Button>
              ) : (
                <p className="text-(length:--text-xs) text-text-secondary">
                  CPU 和内存为均值，网络、磁盘 IO 与连接数为峰值，负载和容量为最新值。
                </p>
              )}
            </div>

            <div
              className={`grid min-w-0 grid-cols-1 gap-4 ${focus === 'all' ? 'md:grid-cols-2' : ''}`}
            >
              {focus !== 'system' && networkChart && (
                <MetricTrend
                  chart={networkChart}
                  data={trends?.network}
                  realtime={live}
                  loading={loadingTrends}
                />
              )}
              {focus !== 'network' && cpuChart && (
                <MetricTrend
                  chart={cpuChart}
                  data={trends?.cpu}
                  realtime={live}
                  loading={loadingTrends}
                />
              )}
            </div>

            {focus !== 'network' && (
              <div className="grid min-w-0 grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
                {systemCharts.map((chart) => (
                  <MetricTrend
                    key={chart.key}
                    chart={chart}
                    data={trends?.[chart.key]}
                    realtime={live}
                    loading={loadingTrends}
                  />
                ))}
              </div>
            )}
          </section>
        )}
      </section>
    </div>
  );
}
