import { RefreshCw } from 'lucide-react';
import { useCallback, useMemo, useState } from 'react';
import type { MonitoringSnapshot } from '@/api/monitoring';
import { nodeTime } from '@/api/nodes';
import { Button } from '@/components/arc/button/button';
import SegmentedControl, {
  type Segment,
} from '@/components/arc/segmented-control/segmented-control';
import { useSharedClock } from '@/hooks/use-clock';
import { type MetricChart, metricCharts } from './metric-chart';
import NodeMetricHistory, { type MetricRange } from './NodeMetricHistory';
import TCPProbeQuality from './TCPProbeQuality';
import TelemetryMonitoring from './TelemetryMonitoring';
import { telemetryCharts } from './telemetry-chart';

const MONITORING_RANGE_OPTIONS: Segment[] = [
  { value: 'live', label: '实时' },
  { value: '1h', label: '1 小时' },
  { value: '6h', label: '6 小时' },
  { value: '24h', label: '24 小时' },
  { value: '2d', label: '2 天' },
  { value: '7d', label: '7 天' },
];

const FOCUS_OPTIONS: Segment[] = [
  { value: 'all', label: '全部' },
  { value: 'network', label: '网络与线路' },
  { value: 'system', label: '系统资源' },
];

export default function NodeMonitoring({
  id,
  active,
  range,
  onRangeChange,
  snapshot,
  connectionState,
  managementOnline,
  syncing,
  onReconnect,
  onRefresh,
}: {
  id: string;
  active: boolean;
  connectionState: string;
  managementOnline: boolean;
  syncing: boolean;
  onReconnect: () => void;
  range: MetricRange;
  onRangeChange: (range: MetricRange) => void;
  snapshot?: MonitoringSnapshot;
  onRefresh: () => void;
}) {
  const now = useSharedClock(5000, active);
  const [focus, setFocus] = useState<'all' | 'network' | 'system'>('all');
  const [refreshSignal, setRefreshSignal] = useState(0);
  const telemetry = snapshot?.telemetry;
  const control = snapshot?.telemetry_control;
  const sampledAt = telemetry?.fast?.sampled_at ?? telemetry?.full?.sampled_at;
  const charts = useMemo(
    () => (telemetry ? telemetryCharts(telemetry, now, control) : metricCharts()),
    [telemetry, now, control],
  );
  const tcpRange = range === 'live' ? '1h' : range;
  const chartFilter = useCallback(
    (chart: MetricChart) => {
      if (focus === 'network') return chart.key === 'network';
      if (focus === 'system') return chart.key !== 'network';
      return true;
    },
    [focus],
  );

  return (
    <section aria-label="主机监控" className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3 pt-4">
        <span role="status" className="text-(length:--text-sm) tabular-nums text-text-secondary">
          {managementOnline && '管理在线，'}
          {control?.reporting_paused && '上报暂缓，'}
          {sampledAt ? `最后采样 ${nodeTime(sampledAt)}` : '尚无采样'}
          {connectionState === 'disabled' && '，实时推送已关闭'}
          {connectionState === 'reconnecting' && '，实时推送重连中'}
        </span>
        <div className="flex flex-wrap gap-2">
          {connectionState === 'closed' && (
            <Button variant="secondary" onClick={onReconnect}>
              重新订阅实时指标
            </Button>
          )}
          <Button
            variant="secondary"
            onClick={onRefresh}
            loading={syncing}
            disabled={syncing}
            title="读取面板最近收到的监控快照"
          >
            <RefreshCw size={16} aria-hidden="true" />
            重新同步监控
          </Button>
        </div>
      </div>
      <div className="v-card flex flex-wrap items-center justify-between gap-3 md:sticky md:top-[calc(env(safe-area-inset-top,0px)+8.25rem)] md:z-20 lg:top-[4.5rem]">
        <div className="flex min-w-0 flex-wrap items-center gap-3">
          <h2 className="v-card-title">数据观测</h2>
          <SegmentedControl
            label="观测时间范围"
            value={range}
            onValueChange={(value) => {
              if (value !== range) onRangeChange(value as MetricRange);
            }}
            options={MONITORING_RANGE_OPTIONS}
          />
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <SegmentedControl
            label="观测指标分组"
            value={focus}
            onValueChange={(value) => setFocus(value as 'all' | 'network' | 'system')}
            options={FOCUS_OPTIONS}
          />
          {range !== 'live' && (
            <Button
              variant="secondary"
              onClick={() => {
                setRefreshSignal((value) => value + 1);
              }}
            >
              <RefreshCw size={16} aria-hidden="true" />
              刷新历史
            </Button>
          )}
        </div>
      </div>
      {focus !== 'system' && (
        <TCPProbeQuality
          key={`tcp-${id}`}
          id={id}
          active={active}
          telemetry={telemetry}
          now={now}
          controlledRange={tcpRange}
          hideRangeControl
          refreshSignal={refreshSignal}
        />
      )}
      <NodeMetricHistory
        id={id}
        active={active}
        range={range}
        onRangeChange={onRangeChange}
        hideRangeControl
        chartFilter={chartFilter}
        refreshTrigger={refreshSignal}
        currentCharts={charts}
        trends={snapshot?.metric_trends}
      />
      {focus !== 'network' && telemetry && snapshot && (
        <TelemetryMonitoring key={id} snapshot={snapshot} telemetry={telemetry} now={now} />
      )}
    </section>
  );
}
