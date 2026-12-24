import { useCallback, useMemo, useState } from 'react';
import type { MonitoringSnapshot } from '@/api/monitoring';
import { nodeTime } from '@/api/nodes';
import { telemetryReceivedAt } from '@/api/telemetry';
import { Button } from '@/components/arc/button/button';
import { NodeClockSkew } from '@/components/node-clock-skew';
import { ObservationControls, type ObservationFocus } from '@/components/observation-controls';
import { RefreshButton } from '@/components/refresh-button';
import { useSharedClock } from '@/hooks/use-clock';
import { type MetricChart, metricCharts } from './metric-chart';
import NodeMetricHistory, { defaultRangeOptions, type MetricRange } from './NodeMetricHistory';
import TCPProbeQuality from './TCPProbeQuality';
import TelemetryMonitoring from './TelemetryMonitoring';
import { telemetryCharts } from './telemetry-chart';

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
  const [focus, setFocus] = useState<ObservationFocus>('all');
  const [refreshSignal, setRefreshSignal] = useState(0);
  const telemetry = snapshot?.telemetry;
  const control = snapshot?.telemetry_control;
  const receivedAt = telemetryReceivedAt(telemetry, telemetry?.fast ? 'fast' : 'full');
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
        <div className="flex flex-wrap items-center gap-2">
          <span role="status" className="text-(length:--text-sm) tabular-nums text-text-secondary">
            {managementOnline && '管理在线，'}
            {control?.reporting_paused && '上报暂缓，'}
            {receivedAt ? `面板接收 ${nodeTime(receivedAt)}` : '尚无接收记录'}
            {connectionState === 'disabled' && '，实时推送已关闭'}
            {connectionState === 'reconnecting' && '，实时推送重连中'}
          </span>
          {managementOnline && <NodeClockSkew seconds={control?.clock_skew_seconds} />}
        </div>
        <div className="flex flex-wrap gap-2">
          {connectionState === 'closed' && (
            <Button variant="secondary" onClick={onReconnect}>
              重新订阅实时指标
            </Button>
          )}
          <RefreshButton
            label="重新同步监控"
            onClick={onRefresh}
            loading={syncing}
            disabled={syncing}
            tooltip="读取面板最近收到的监控快照"
          />
        </div>
      </div>
      <div className="v-card flex flex-wrap items-center justify-between gap-3 md:sticky max-lg:[@media(height<30rem)]:static md:top-[calc(env(safe-area-inset-top,0px)+8.25rem)] md:z-20 lg:top-[4.5rem]">
        <ObservationControls
          range={range}
          options={defaultRangeOptions}
          onRangeChange={(value) => onRangeChange(value as MetricRange)}
          focus={focus}
          onFocusChange={setFocus}
          onRefresh={() => setRefreshSignal((value) => value + 1)}
        />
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
      {focus !== 'system' && telemetry && snapshot && (
        <TelemetryMonitoring key={id} snapshot={snapshot} telemetry={telemetry} now={now} />
      )}
    </section>
  );
}
