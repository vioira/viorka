import { AlertCircle, ChevronRight, RefreshCw } from 'lucide-react';
import { useState } from 'react';
import { Link, useNavigate, useOutletContext } from 'react-router';
import type { Session } from '@/api/auth';
import type { TrafficRange } from '@/api/overview';
import { Button } from '@/components/arc/button/button';
import { LineChart } from '@/components/arc/line-chart/line-chart';
import { MetricCard } from '@/components/arc/metric-card/metric-card';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import EmptyStates from '@/components/empty-states';
import InitialSkeleton from '@/components/initial-skeleton';
import NodeInventory from '@/components/node-inventory';
import { GenerateEnrollment } from '@/components/registration/RegistrationDialogs';
import { useNodes } from '@/hooks/use-nodes';
import { useOverview } from '../use-overview';

const ranges = [
  { value: 'day', label: '今日' },
  { value: 'week', label: '近 7 天' },
  { value: 'month', label: '近 30 天' },
];
const series = [
  { key: 'outbound', label: '出站', color: 'var(--foreground)', area: false },
  { key: 'inbound', label: '入站', color: 'var(--accent)', area: false },
];

function Stat({
  label,
  value,
  suffix,
  context,
  loading = false,
}: {
  label: string;
  value: number | null | undefined;
  suffix?: string;
  context: string;
  loading?: boolean;
}) {
  if (value != null)
    return (
      <MetricCard
        label={label}
        value={value}
        suffix={suffix}
        decimals={suffix === ' %' || suffix === ' GB' ? 2 : 0}
        context={context}
      />
    );
  return (
    <article className="min-h-44 rounded-(--radius-panel) border-[1px] border-border bg-(--surface) p-5">
      <p className="text-(length:--text-sm) text-text-secondary">{label}</p>
      <div className="my-4 min-h-10">
        {loading ? (
          <InitialSkeleton lines={1} label={`正在读取${label}`} />
        ) : (
          <span className="text-(length:--text-2xl)">—</span>
        )}
      </div>
      <p className="text-(length:--text-sm) text-text-secondary">{context}</p>
    </article>
  );
}

export default function OverviewPage() {
  const session = useOutletContext<Session>();
  const navigate = useNavigate();
  const [range, setRange] = useState<TrafficRange>('week');
  const { overview, traffic, loading, trafficLoading, refresh } = useOverview(range);
  const nodes = useNodes(5, 'overview-load');
  const busy = loading || trafficLoading || nodes.loading;
  const awaitingStats = loading && !overview;
  const awaitingTraffic = trafficLoading && !traffic;
  const trafficValue =
    traffic?.rx_bytes != null && traffic.tx_bytes != null
      ? Number(BigInt(traffic.rx_bytes) + BigInt(traffic.tx_bytes)) / 1e9
      : null;
  const points =
    traffic?.points.map((point) => ({
      key: point.date,
      label: `${point.date}${point.partial ? '（数据不完整）' : ''}`,
      axisLabel: point.date.slice(5),
      values: {
        outbound: Number(point.tx_bytes ?? 0) / 1e9,
        inbound: Number(point.rx_bytes ?? 0) / 1e9,
      },
    })) ?? [];
  const title = `${ranges.find((item) => item.value === range)?.label}流量`;
  return (
    <>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <SegmentedControl
          label="流量统计范围"
          value={range}
          onValueChange={(value) => setRange(value as TrafficRange)}
          options={ranges}
        />
        <div className="ml-auto flex flex-wrap justify-end gap-2">
          <Button
            loading={busy}
            variant="secondary"
            disabled={busy}
            onClick={() => {
              refresh();
              void nodes.refresh();
            }}
          >
            <RefreshCw size={16} aria-hidden="true" />
            刷新总览
          </Button>
          <GenerateEnrollment
            session={session}
            disabled={session.user.role !== 'admin'}
            triggerLabel="添加节点"
            onCreated={() => {
              refresh();
              return nodes.created();
            }}
          />
        </div>
      </div>
      <div
        className="grid min-w-0 gap-4 sm:grid-cols-2 xl:grid-cols-4"
        role="group"
        aria-label="运行指标"
        aria-busy={loading || trafficLoading}
      >
        <Stat
          label="节点"
          value={overview?.nodes}
          suffix=" 台"
          loading={awaitingStats}
          context={
            overview
              ? `${overview.online} 在线，${overview.offline} 离线，${overview.pending} 待注册，${overview.disabled} 已禁用`
              : '节点数量未知'
          }
        />
        <Stat
          label="代理服务"
          value={overview?.services}
          suffix=" 个"
          loading={awaitingStats}
          context={
            overview
              ? `${overview.synced} 已同步，${overview.pending_services} 待同步，${overview.failed_services} 同步失败`
              : '服务数量未知'
          }
        />
        <Stat
          label={title}
          value={trafficValue}
          suffix=" GB"
          loading={awaitingTraffic}
          context={
            traffic
              ? trafficValue == null
                ? '尚无流量记录'
                : traffic.partial
                  ? '已上报用量，部分数据缺失或过期'
                  : '入站与出站合计'
              : '流量尚未读取'
          }
        />
        <Stat
          label="任务成功率"
          value={overview?.tasks.success_rate}
          suffix=" %"
          loading={awaitingStats}
          context={
            overview
              ? `近 24 小时 ${overview.tasks.total} 个任务，${overview.tasks.failed} 个失败`
              : '任务统计未知'
          }
        />
      </div>
      <div className="grid gap-4 xl:grid-cols-[minmax(0,1.9fr)_minmax(0,1fr)]">
        <section
          aria-labelledby="traffic-heading"
          className="min-w-0 rounded-(--radius-panel) border-[1px] border-border bg-(--surface) p-5"
        >
          <h2 id="traffic-heading" className="font-medium">
            全网流量
          </h2>
          <p className="mt-1 mb-4 text-(length:--text-xs) text-text-secondary">
            按日记录起始日期汇总
            {traffic ? `（${traffic.timezone}），统计 ${traffic.expected_nodes} 个已注册节点` : ''}
          </p>
          {awaitingTraffic ? (
            <div className="min-h-50" aria-busy="true">
              <InitialSkeleton key={range} label="正在读取流量趋势" />
            </div>
          ) : !points.length ? (
            <EmptyStates
              headingLevel={3}
              variant={traffic ? 'empty' : 'unknown'}
              title={traffic ? '此时间范围暂无流量记录' : '流量尚未读取'}
            />
          ) : (
            <LineChart
              label={title}
              data={points}
              series={series}
              unit="GB"
              height={200}
              categoryLabel="日期"
              formatValue={(value) => value.toFixed(2)}
              emptyLabel={traffic ? '此时间范围暂无流量记录' : '流量尚未读取'}
            />
          )}
        </section>
        <section
          aria-labelledby="attention-heading"
          className="min-w-0 rounded-(--radius-panel) border-[1px] border-border bg-(--surface) p-5"
        >
          <h2 id="attention-heading" className="font-medium">
            需要关注
          </h2>
          <ul className="mt-6 space-y-6">
            {overview?.attention.map((item) => (
              <li key={`${item.node_id}-${item.title}`} className="flex items-start gap-3">
                <AlertCircle
                  size={16}
                  aria-hidden="true"
                  className={`mt-1 shrink-0 ${item.tone === 'danger' ? 'text-danger' : 'text-warning'}`}
                />
                <div className="min-w-0 wrap-anywhere">
                  <Link
                    className="font-medium hover:underline"
                    to={`/nodes/${encodeURIComponent(item.node_id)}`}
                  >
                    {item.title}
                  </Link>
                  <p className="mt-1 text-(length:--text-xs) leading-relaxed text-text-secondary">
                    {item.detail}
                  </p>
                </div>
              </li>
            ))}
          </ul>
          {awaitingStats ? (
            <div className="min-h-50" aria-busy="true">
              <InitialSkeleton label="正在读取关注事项" />
            </div>
          ) : (
            !overview?.attention.length && (
              <EmptyStates
                headingLevel={3}
                variant={overview ? 'empty' : 'unknown'}
                title={overview ? '暂无需要关注的事项' : '提醒尚未读取'}
              />
            )
          )}
        </section>
      </div>
      <NodeInventory
        observe={nodes.observe}
        framed
        nodes={nodes.nodes}
        loaded={nodes.loaded}
        loading={nodes.loading}
        emptyMessage="暂无节点"
        onRowClick={(node) =>
          void navigate(`/nodes/${encodeURIComponent(node.id)}`, { state: { initialNode: node } })
        }
        headerAction={
          <Link
            to="/nodes"
            className="inline-flex items-center gap-1 text-(length:--text-xs) font-medium text-accent hover:underline"
          >
            查看全部节点
            <ChevronRight size={14} strokeWidth={1.75} aria-hidden="true" />
          </Link>
        }
      />
    </>
  );
}
