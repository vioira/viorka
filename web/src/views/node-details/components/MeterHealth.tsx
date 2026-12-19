import { useCallback, useEffect, useRef, useState } from 'react';
import { Link, useLocation } from 'react-router';
import { type AgentHealthSnapshot, serviceMeterLabels } from '@/api/agent-health';
import { getMeterHealth, type MeterHealthItem, type MeterHealthPage } from '@/api/meter-health';
import { listTasks } from '@/api/tasks';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import DataTable from '@/components/data-table';
import Pagination from '@/components/pagination';
import { RefreshButton } from '@/components/refresh-button';
import { useRealtimeConnection, useServerEvent } from '@/hooks/realtime';
import { useSharedClock } from '@/hooks/use-clock';
import { usePageList } from '@/hooks/use-page-list';
import { formatBytes } from '@/utils/byte-units';
import { CalibrationResult } from '@/views/nodes/components/CalibrationResult';
import TaskStatus from '@/views/tasks/components/TaskStatus';
import TaskTime from '@/views/tasks/components/TaskTime';
import { calibrationReceipt } from '@/views/tasks/task-display';

const states = {
  normal: ['正常', 'success'],
  waiting: ['等待首次计量', 'neutral'],
  expiring: ['即将过期', 'warning'],
  expired: ['计量过期', 'danger'],
  error: ['计量异常', 'danger'],
} as const;

const reasons = {
  restore_pending: '恢复后尚未核对当前凭据',
  grant_failed: '共享授权同步失败，请检查引擎任务',
  meter_disabled: 'sing-box 未启用按用户计量',
  counter_gap: '计数器不连续，部分用量未知',
  invalid_sample: '读数时间异常，请核对节点时钟',
  period_changed: '账期已切换，等待新基线',
  permission_denied: serviceMeterLabels.permission_denied,
  unsupported: serviceMeterLabels.unsupported,
  table_error: serviceMeterLabels.table_error,
} as const;

type Snapshot = MeterHealthPage & { receivedAt: number };

function MeterCountdown({ expires, snapshot }: { expires: string; snapshot: Snapshot }) {
  const { connected, enabled } = useRealtimeConnection();
  const live = connected && enabled;
  const now = useSharedClock(1000, live);
  // Use the server's freshness interval. The browser clock can be skewed.
  const elapsed = live ? Math.max(0, now - snapshot.receivedAt) : 0;
  const remaining = Date.parse(expires) - Date.parse(snapshot.checked_at) - elapsed;
  if (live && remaining <= 0) return <p>已到期，等待重新核对</p>;
  return (
    <p>
      {live ? '剩余' : '检查时剩余'} {Math.max(0, Math.ceil(remaining / 1000))} 秒
    </p>
  );
}

function MeterReading({ item, snapshot }: { item: MeterHealthItem; snapshot?: Snapshot }) {
  return (
    <div className="space-y-1 text-text-secondary wrap-anywhere tabular-nums">
      {item.sampled_at && <TaskTime value={item.sampled_at} />}
      {item.state === 'waiting' && <p>尚未收到有效读数</p>}
      {item.state === 'expiring' && item.expires_at && snapshot && (
        <MeterCountdown expires={item.expires_at} snapshot={snapshot} />
      )}
      {item.reason && <p>{reasons[item.reason]}</p>}
    </div>
  );
}

type MeterHealthProps = {
  nodeID: string;
  fullSampledAt?: string;
  serviceMeter?: AgentHealthSnapshot['service_meter'];
};

function BillingMeters({ nodeID, fullSampledAt, serviceMeter }: MeterHealthProps) {
  const [snapshot, setSnapshot] = useState<Snapshot>();
  const { connected, enabled } = useRealtimeConnection();
  const live = connected && enabled;
  const fetchPage = useCallback(
    async (index: number, signal: AbortSignal, size: number) => {
      const page = await getMeterHealth(nodeID, index, size, signal);
      if (!signal.aborted) setSnapshot({ ...page, receivedAt: Date.now() });
      return page;
    },
    [nodeID],
  );
  useServerEvent(
    (event) => {
      if (
        event.type === 'ready' ||
        (event.type === 'change' &&
          event.change.kind === 'engines' &&
          (!event.change.node_id || event.change.node_id === nodeID))
      )
        void refresh();
    },
    [{ kind: 'engines', node_id: nodeID }],
  );
  const meters = usePageList({
    enabled: true,
    defaultPageSize: 10,
    errorMessage: '读取流量计量状态失败',
    fetchPage,
  });
  const { refresh } = meters;

  const lastSample = useRef({ fullSampledAt, serviceMeter });
  useEffect(() => {
    if (
      lastSample.current.fullSampledAt === fullSampledAt &&
      lastSample.current.serviceMeter === serviceMeter
    )
      return;
    lastSample.current = { fullSampledAt, serviceMeter };
    if (live) void refresh();
  }, [fullSampledAt, serviceMeter, refresh, live]);
  // Read once at the next actual warning or expiry boundary. No periodic
  // requests, and no synthetic status changes when the stream is offline.
  useEffect(() => {
    if (!snapshot?.next_change_at || !live) return;
    const remaining = Date.parse(snapshot.next_change_at) - Date.parse(snapshot.checked_at);
    const timer = setTimeout(() => void refresh(), Math.max(1000, remaining + 100));
    return () => clearTimeout(timer);
  }, [snapshot, refresh, live]);

  return (
    <section
      id="meter-health"
      tabIndex={-1}
      className="v-card min-w-0 scroll-mt-24 space-y-4"
      aria-label="流量计量健康"
    >
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 space-y-1">
          <h2 className="v-card-title">流量计量健康</h2>
          <p className="v-card-description">
            同一账期内读数有效 10 分钟，提前 2 分钟预警。用量按用户和额度类型汇总。
          </p>
          {serviceMeter && (
            <p className="text-(length:--text-sm) text-text-secondary wrap-anywhere">
              独享服务计量 {serviceMeterLabels[serviceMeter]}
            </p>
          )}
        </div>
        <Button
          size="sm"
          type="button"
          variant="secondary"
          loading={meters.loading}
          disabled={meters.loading}
          onClick={() => void refresh()}
        >
          重新检查计量
        </Button>
      </div>
      {snapshot && (
        <div
          role="status"
          className="flex flex-wrap gap-x-4 gap-y-2 text-(length:--text-xs) tabular-nums text-text-secondary"
        >
          <span>
            上次检查 <TaskTime value={snapshot.checked_at} />
          </span>
          {snapshot.expiring > 0 && (
            <Badge tone="warning" size="sm">
              即将过期 {snapshot.expiring} 项
            </Badge>
          )}
          {(snapshot.expired > 0 || snapshot.affected_users > 0) && (
            <span>
              {snapshot.expired > 0 && `已过期 ${snapshot.expired} 项，`}计量保护影响{' '}
              {snapshot.affected_users} 名用户和 {snapshot.affected_lines} 条线路
            </span>
          )}
        </div>
      )}
      <DataTable
        caption="当前授权和线路计量"
        loading={meters.loading}
        loaded={meters.loaded}
        error={meters.error}
        onRetry={meters.retry}
        rows={meters.items}
        rowKey={(row) => JSON.stringify([row.user_id, row.engine_id, row.service_id])}
        emptyMessage="该节点尚未分配用户计量"
        unknownMessage="计量状态未知"
        minWidth={680}
        columns={[
          {
            key: 'username',
            label: '用户',
            mobileRole: 'title',
            sortable: false,
            render: (_, item) => (
              <Link
                className="text-accent-strong hover:underline focus-visible:underline wrap-anywhere"
                to={`/subscriptions/members/${encodeURIComponent(item.user_id)}`}
              >
                {item.username}
              </Link>
            ),
          },
          {
            key: 'service_id',
            label: '计量对象',
            mobileRole: 'subtitle',
            sortable: false,
            render: (_, item) => (
              <span className="wrap-anywhere">
                {item.engine} / {item.service_id}
              </span>
            ),
          },
          {
            key: 'state',
            label: '状态',
            mobileRole: 'status',
            sortable: false,
            render: (_, item) => (
              <Badge size="sm" tone={states[item.state][1]}>
                {states[item.state][0]}
              </Badge>
            ),
          },
          {
            key: 'sampled_at',
            label: '最近读数',
            mobileRole: 'wide',
            sortable: false,
            render: (_, item) => <MeterReading item={item} snapshot={snapshot} />,
          },
          {
            key: 'used_bytes',
            label: '用户本期用量',
            sortable: false,
            render: (_, item) => (
              <span className="tabular-nums">
                {item.kind === 'subscription' ? '订阅' : '中转'} {formatBytes(item.used_bytes)}
                {!item.required && '（仅观察）'}
              </span>
            ),
          },
        ]}
      />
      {meters.loaded && meters.total > 0 && (
        <Pagination
          label="计量状态分页"
          page={meters.page}
          pageSize={meters.pageSize}
          total={meters.total}
          onPageChange={meters.goToPage}
          onPageSizeChange={meters.changePageSize}
          busy={meters.loading}
        />
      )}
    </section>
  );
}

function CalibrationHistory({ nodeID }: { nodeID: string }) {
  const fetchPage = useCallback(
    (index: number, signal: AbortSignal, size: number) =>
      listTasks('all', index, signal, { node_id: nodeID, operation: 'traffic.calibrate' }, size),
    [nodeID],
  );
  useServerEvent(
    (event) => {
      if (
        event.type === 'ready' ||
        (event.type === 'change' &&
          event.change.kind === 'tasks' &&
          (!event.change.node_id || event.change.node_id === nodeID) &&
          (!event.change.task || event.change.task.operation === 'traffic.calibrate'))
      )
        void history.refresh();
    },
    [{ kind: 'tasks', node_id: nodeID }],
  );
  const history = usePageList({
    enabled: true,
    defaultPageSize: 10,
    errorMessage: '读取校准历史失败',
    fetchPage,
  });

  return (
    <section
      id="calibration-history"
      tabIndex={-1}
      className="v-card min-w-0 scroll-mt-24 space-y-4"
      aria-label="流量校准历史"
    >
      <div className="flex flex-wrap justify-between items-center gap-3">
        <h2 className="v-card-title">流量校准历史</h2>
        <RefreshButton
          label="刷新校准历史"
          loading={history.loading}
          disabled={history.loading}
          onClick={() => void history.refresh()}
        />
      </div>
      <DataTable
        loading={history.loading}
        loaded={history.loaded}
        error={history.error}
        onRetry={history.retry}
        caption="节点网卡流量校准历史"
        rows={history.items}
        rowKey="id"
        emptyMessage="暂无流量校准记录"
        unknownMessage="校准历史尚未读取"
        minWidth={640}
        columns={[
          {
            key: 'created_at',
            label: '提交时间',
            mobileRole: 'title',
            sortable: false,
            render: (_, task) => <TaskTime value={task.created_at} />,
          },
          {
            key: 'state',
            label: '状态',
            mobileRole: 'status',
            sortable: false,
            render: (_, task) =>
              task.state === 'succeeded' && !calibrationReceipt(task) ? (
                <Badge tone="warning" size="sm">
                  回执待核对
                </Badge>
              ) : (
                <TaskStatus state={task.state} errorCode={task.error_code} />
              ),
          },
          {
            key: 'result',
            label: '校准前后与差值',
            mobileRole: 'wide',
            sortable: false,
            render: (_, task) => <CalibrationResult task={task} />,
          },
        ]}
      />
      {history.loaded && history.total > 0 && (
        <Pagination
          label="校准历史分页"
          page={history.page}
          pageSize={history.pageSize}
          total={history.total}
          onPageChange={history.goToPage}
          onPageSizeChange={history.changePageSize}
          busy={history.loading}
        />
      )}
    </section>
  );
}

export default function MeterHealth(props: MeterHealthProps) {
  const { hash } = useLocation();
  useEffect(() => {
    if (hash !== '#meter-health' && hash !== '#calibration-history') return;
    const section = document.getElementById(hash.slice(1));
    section?.focus({ preventScroll: true });
    section?.scrollIntoView({ block: 'start' });
  }, [hash]);
  return (
    <>
      <BillingMeters {...props} />
      <CalibrationHistory nodeID={props.nodeID} />
    </>
  );
}
