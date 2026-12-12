import { RefreshCw } from 'lucide-react';
import { Link, useLocation, useOutletContext } from 'react-router';
import type { Session } from '@/api/auth';
import { nodeState } from '@/api/nodes';
import type { TrafficRange } from '@/api/overview';
import { Button } from '@/components/arc/button/button';
import { MetricCard, type MetricCardProps } from '@/components/arc/metric-card/metric-card';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import InitialSkeleton from '@/components/initial-skeleton';
import { GenerateEnrollment } from '@/components/registration/RegistrationDialogs';
import { useQueryChoice } from '@/hooks/use-query-choice';
import { byteAmount } from '@/utils/byte-units';
import { useOverview } from '../use-overview';
import { AttentionPanel } from './AttentionPanel';
import { OperationalInsights } from './OperationalInsights';
import { TrafficPanel } from './TrafficPanel';

const ranges = [
  { value: 'day', label: '今日' },
  { value: 'week', label: '近 7 天' },
  { value: 'month', label: '近 30 天' },
];

function Stat({
  label,
  to,
  value,
  suffix,
  context,
  change,
  changeTone,
  changeTo,
  changeLabel,
  decimals = 0,
  loading = false,
}: {
  label: string;
  to: string;
  value: number | null | undefined;
  suffix?: string;
  context: string;
  change?: string;
  changeTone?: MetricCardProps['changeTone'];
  changeTo?: string;
  changeLabel?: string;
  decimals?: number;
  loading?: boolean;
}) {
  if (value != null) {
    if (change && changeTo) {
      return (
        <div className="isolate relative grid min-w-0 rounded-(--radius-surface) has-[>[data-card-link]:hover]:text-accent">
          <Link
            to={to}
            data-card-link=""
            className="absolute inset-0 z-1 rounded-(--radius-surface)"
            aria-label={label}
          />
          <MetricCard
            label={label}
            value={value}
            suffix={suffix}
            decimals={decimals}
            context={context}
            change={change}
            changeTone={changeTone}
            renderChange={(chip) => (
              <Link
                to={changeTo}
                className="relative z-2 inline-flex rounded-(--radius-pill)"
                aria-label={changeLabel ?? change}
              >
                {chip}
              </Link>
            )}
          />
        </div>
      );
    }
    return (
      <Link
        to={to}
        className="grid min-w-0 rounded-(--radius-surface) hover:text-accent"
        aria-label={label}
      >
        <MetricCard
          label={label}
          value={value}
          suffix={suffix}
          decimals={decimals}
          context={context}
          change={change}
          changeTone={changeTone}
        />
      </Link>
    );
  }
  return (
    <article className="v-card flex min-h-44 flex-col p-6">
      <div className="mb-8 flex min-h-7 items-center justify-between gap-3">
        <p className="text-(length:--text-sm) text-text-secondary">{label}</p>
      </div>
      <div className="min-h-9">
        {loading ? (
          <InitialSkeleton lines={1} label={`正在读取${label}`} />
        ) : (
          <span className="text-(length:--text-2xl) tabular-nums">—</span>
        )}
      </div>
      <p className="mt-4 text-(length:--text-sm) text-text-muted">{context}</p>
    </article>
  );
}

export default function OverviewPage() {
  const session = useOutletContext<Session>();
  const isAdmin = session.user.role === 'admin';
  const [range, setRange] = useQueryChoice('range', 'week', ['day', 'week', 'month']);
  const { overview, traffic, loading, trafficLoading, refresh } = useOverview(range);

  const location = useLocation();
  const trafficParams = new URLSearchParams(location.search);
  trafficParams.set('traffic', 'ranking');
  const busy = loading || trafficLoading;
  const awaitingStats = loading && !overview;
  const awaitingTraffic = trafficLoading && !traffic;

  const trafficBytes =
    traffic?.rx_bytes != null && traffic.tx_bytes != null
      ? BigInt(traffic.rx_bytes) + BigInt(traffic.tx_bytes)
      : null;
  const trafficAmount = trafficBytes == null ? null : byteAmount(Number(trafficBytes));
  const rangeLabel = ranges.find((item) => item.value === range)?.label ?? '近 7 天';
  const trafficTitle = `${rangeLabel}流量`;

  const nodeIssue = (['offline', 'pending', 'disabled'] as const).find(
    (state) => overview && overview[state] > 0,
  );
  const nodeChange =
    overview && nodeIssue
      ? `${overview[nodeIssue]} 台${nodeState(nodeIssue)}`
      : overview && overview.nodes > 0 && overview.online === overview.nodes
        ? '全部在线'
        : undefined;
  const nodeChangeTone = nodeIssue
    ? ({ offline: 'danger', pending: 'warning', disabled: 'neutral' } as const)[nodeIssue]
    : 'success';

  const serviceChange = overview
    ? overview.failed_services > 0
      ? `${overview.failed_services} 失败`
      : overview.pending_services > 0
        ? `${overview.pending_services} 待同步`
        : overview.services > 0
          ? '已同步'
          : undefined
    : undefined;
  const serviceChangeTone: MetricCardProps['changeTone'] = overview
    ? overview.failed_services > 0
      ? 'danger'
      : overview.pending_services > 0
        ? 'warning'
        : 'success'
    : 'neutral';

  const memberSummary = overview?.members;
  const memberChange = memberSummary
    ? memberSummary.quota > 0
      ? `${memberSummary.quota} 配额异常`
      : memberSummary.attention > 0
        ? `${memberSummary.attention} 待关注`
        : memberSummary.healthy > 0
          ? '状态健康'
          : memberSummary.inactive > 0
            ? `${memberSummary.inactive} 停用`
            : undefined
    : undefined;
  const memberChangeTone: MetricCardProps['changeTone'] = memberSummary
    ? memberSummary.quota > 0
      ? 'danger'
      : memberSummary.attention > 0
        ? 'warning'
        : memberSummary.healthy > 0
          ? 'success'
          : 'neutral'
    : 'neutral';

  const relayTotal = overview?.relays?.total ?? 0;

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
          <Button loading={busy} variant="secondary" disabled={busy} onClick={() => refresh()}>
            <RefreshCw size={16} aria-hidden="true" />
            刷新总览
          </Button>
          <GenerateEnrollment
            session={session}
            disabled={!isAdmin}
            triggerLabel="添加节点"
            onCreated={async () => {
              refresh();
            }}
          />
        </div>
      </div>

      <div
        className="grid min-w-0 gap-4 sm:grid-cols-2 xl:grid-cols-4"
        role="group"
        aria-label="运行指标"
        aria-busy={busy}
      >
        <Stat
          to="/nodes?state=online"
          label="在线节点"
          value={overview?.online}
          suffix={overview ? ` / ${overview.nodes}` : ' 台'}
          change={nodeChange}
          changeTone={nodeChangeTone}
          changeTo={nodeIssue && `/nodes?state=${nodeIssue}`}
          changeLabel={nodeIssue && `查看 ${nodeChange}节点`}
          loading={awaitingStats}
          context={
            overview
              ? `${overview.online} 在线，${overview.offline} 离线，${overview.pending} 待注册，${overview.disabled} 已禁用`
              : '节点数量未知'
          }
        />
        <Stat
          to="/proxy/services"
          label="代理与中转"
          value={overview ? overview.services + relayTotal : undefined}
          suffix=" 个"
          change={serviceChange}
          changeTone={serviceChangeTone}
          loading={awaitingStats}
          context={
            overview
              ? `${overview.synced} 已同步，${overview.pending_services} 待同步，${overview.failed_services} 失败`
              : '服务数量未知'
          }
        />
        <Stat
          to={`?${trafficParams}#traffic-heading`}
          label={trafficTitle}
          value={trafficAmount?.value}
          suffix={trafficAmount ? ` ${trafficAmount.unit}` : undefined}
          decimals={trafficAmount?.decimals}
          change={traffic?.partial ? '部分采样' : undefined}
          changeTone="warning"
          loading={awaitingTraffic}
          context={
            traffic
              ? trafficAmount == null
                ? '尚无流量记录'
                : traffic.partial
                  ? '已上报用量，部分数据缺失或过期'
                  : '入站与出站合计'
              : '流量尚未读取'
          }
        />
        {isAdmin ? (
          <Stat
            to="/subscriptions"
            label="订阅成员"
            value={memberSummary?.total}
            suffix=" 位"
            change={memberChange}
            changeTone={memberChangeTone}
            loading={awaitingStats}
            context={
              memberSummary
                ? `${memberSummary.healthy} 健康，${memberSummary.quota} 配额异常，${memberSummary.attention} 待关注，${memberSummary.inactive} 停用`
                : '成员统计未知'
            }
          />
        ) : (
          <Stat
            to="/operations/tasks"
            label="任务成功率"
            value={overview?.tasks.success_rate}
            suffix=" %"
            decimals={1}
            loading={awaitingStats}
            context={
              overview
                ? `近 24 小时 ${overview.tasks.total} 个任务，${overview.tasks.failed} 个失败`
                : '任务统计未知'
            }
          />
        )}
      </div>

      <div className="grid gap-4 xl:grid-cols-[minmax(0,1.85fr)_minmax(0,1fr)]">
        <TrafficPanel
          title={trafficTitle}
          rangeKey={range}
          traffic={traffic}
          throughput={overview?.throughput}
          awaitingTraffic={awaitingTraffic}
        />
        <AttentionPanel
          items={overview?.attention}
          loaded={Boolean(overview)}
          awaitingStats={awaitingStats}
          isAdmin={isAdmin}
        />
      </div>

      <OperationalInsights overview={overview} awaitingStats={awaitingStats} isAdmin={isAdmin} />
    </>
  );
}
