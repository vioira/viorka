import { RefreshCw } from 'lucide-react';
import { useCallback, useMemo, useState } from 'react';
import type { MonitoringSnapshot } from '@/api/monitoring';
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
  onRefresh,
}: {
  id: string;
  active: boolean;
  connectionState?: string;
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
      {!telemetry && (
        <div className="space-y-4 pt-6">
          <p className="text-text-secondary">
            {snapshot ? '尚未收到监控，请连接支持 telemetry v3 的 Agent。' : '正在读取监控…'}
          </p>
          <Button variant="secondary" onClick={onRefresh}>
            <RefreshCw size={16} aria-hidden="true" />
            重新同步监控
          </Button>
        </div>
      )}
      <div className="v-card flex flex-wrap items-center justify-between gap-3 md:sticky md:top-[calc(env(safe-area-inset-top,0px)+8.25rem)] md:z-20 lg:top-[4.5rem]">
        <div className="flex min-w-0 flex-wrap items-center gap-3">
          <h2 className="v-card-title">数据观测</h2>
          {control?.reporting_paused && (
            <span role="status" className="text-(length:--text-sm) text-text-secondary">
              上报暂缓，
              {telemetry?.fast
                ? `最后采样 ${new Date(telemetry.fast.sampled_at).toLocaleString()}`
                : '尚无采样'}
            </span>
          )}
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
                onRefresh();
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
