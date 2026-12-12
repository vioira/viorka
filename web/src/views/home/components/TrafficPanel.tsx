import { ChevronRight } from 'lucide-react';
import { Link } from 'react-router';
import type { OverviewThroughput, OverviewTraffic } from '@/api/overview';
import { Badge } from '@/components/arc/badge/badge';
import { LineChart } from '@/components/arc/line-chart/line-chart';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import EmptyStates from '@/components/empty-states';
import InitialSkeleton from '@/components/initial-skeleton';
import { UsageBar } from '@/components/usage/UsageBar';
import { useQueryChoice } from '@/hooks/use-query-choice';
import { formatByteRate, formatBytes } from '@/utils/byte-units';

const formatTraffic = (value: Parameters<typeof formatBytes>[0]) => formatBytes(value, '—');

const viewOptions = [
  { value: 'trend', label: '趋势折线' },
  { value: 'ranking', label: '消耗排行' },
];

const series = [
  { key: 'inbound', label: '入站', color: 'var(--traffic-download)', area: false },
  { key: 'outbound', label: '出站', color: 'var(--traffic-upload)', area: false },
];

type TrafficPanelProps = {
  title: string;
  rangeKey: string;
  traffic: OverviewTraffic | undefined;
  throughput: OverviewThroughput | undefined;
  awaitingTraffic: boolean;
};

export function TrafficPanel({
  title,
  rangeKey,
  traffic,
  throughput,
  awaitingTraffic,
}: TrafficPanelProps) {
  const [view, setView] = useQueryChoice('traffic', 'trend', ['trend', 'ranking']);

  const points =
    traffic?.points.map((point) => ({
      key: point.date,
      label: `${point.date}${point.partial ? '（数据不完整）' : ''}`,
      axisLabel: point.date.slice(5),
      values: {
        inbound: point.rx_bytes == null ? null : Number(point.rx_bytes),
        outbound: point.tx_bytes == null ? null : Number(point.tx_bytes),
      },
    })) ?? [];

  const peakBytes = traffic?.points.reduce<bigint | null>((best, point) => {
    if (point.rx_bytes == null || point.tx_bytes == null) return best;
    const total = BigInt(point.rx_bytes) + BigInt(point.tx_bytes);
    return best == null || total > best ? total : best;
  }, null);

  const topNodes = traffic?.top_nodes ?? [];

  return (
    <section aria-labelledby="traffic-heading" className="v-card flex min-w-0 flex-col p-5">
      <div className="mb-4 flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <h2 id="traffic-heading" className="text-(length:--text-base) font-medium">
            全网流量
          </h2>
          <p className="mt-1 text-(length:--text-xs) text-text-secondary tabular-nums">
            按日记录起始日期汇总
            {traffic ? `（${traffic.timezone}），统计 ${traffic.expected_nodes} 个已注册节点` : ''}
          </p>
        </div>
        <SegmentedControl
          label="全网流量视角"
          value={view}
          onValueChange={(next) => setView(next as 'trend' | 'ranking')}
          options={viewOptions}
        />
      </div>

      {!awaitingTraffic && traffic && (
        <div className="mb-4 grid grid-cols-2 gap-2.5 sm:grid-cols-4">
          <div className="min-w-0 rounded-(--radius-control) border border-border-subtle bg-surface-muted px-3 py-2.5">
            <p className="truncate text-(length:--text-xs) text-text-secondary">实时聚合吞吐</p>
            <p className="mt-1 truncate text-(length:--text-sm) font-medium tabular-nums">
              {throughput?.rx_bytes_per_second != null
                ? `↓ ${formatByteRate(throughput.rx_bytes_per_second)}`
                : '无实时采样'}
            </p>
            <p className="mt-0.5 truncate text-(length:--text-xs) text-text-secondary tabular-nums">
              {throughput?.tx_bytes_per_second != null
                ? `↑ ${formatByteRate(throughput.tx_bytes_per_second)}`
                : throughput
                  ? `${throughput.reporting_nodes}/${throughput.online_nodes} 节点上报`
                  : '等待节点遥测'}
            </p>
          </div>
          <div className="min-w-0 rounded-(--radius-control) border border-border-subtle bg-surface-muted px-3 py-2.5">
            <p className="flex items-center gap-1.5 truncate text-(length:--text-xs) text-text-secondary">
              <span
                className="size-2 shrink-0 rounded-full"
                style={{ backgroundColor: 'var(--traffic-download)' }}
                aria-hidden="true"
              />
              区间入站
            </p>
            <p className="mt-1 truncate text-(length:--text-sm) font-medium tabular-nums">
              {formatTraffic(traffic.rx_bytes)}
            </p>
            <p className="mt-0.5 truncate text-(length:--text-xs) text-text-secondary">下载方向</p>
          </div>
          <div className="min-w-0 rounded-(--radius-control) border border-border-subtle bg-surface-muted px-3 py-2.5">
            <p className="flex items-center gap-1.5 truncate text-(length:--text-xs) text-text-secondary">
              <span
                className="size-2 shrink-0 rounded-full"
                style={{ backgroundColor: 'var(--traffic-upload)' }}
                aria-hidden="true"
              />
              区间出站
            </p>
            <p className="mt-1 truncate text-(length:--text-sm) font-medium tabular-nums">
              {formatTraffic(traffic.tx_bytes)}
            </p>
            <p className="mt-0.5 truncate text-(length:--text-xs) text-text-secondary">上传方向</p>
          </div>
          <div className="min-w-0 rounded-(--radius-control) border border-border-subtle bg-surface-muted px-3 py-2.5">
            <p className="truncate text-(length:--text-xs) text-text-secondary">单日峰值</p>
            <p className="mt-1 truncate text-(length:--text-sm) font-medium tabular-nums">
              {formatTraffic(peakBytes)}
            </p>
            <p className="mt-0.5 truncate text-(length:--text-xs) text-text-secondary">
              {traffic.partial ? '部分日期不完整' : '全部节点完整上报'}
            </p>
          </div>
        </div>
      )}

      {awaitingTraffic ? (
        <div className="min-h-56" aria-busy="true">
          <InitialSkeleton key={rangeKey} label="正在读取流量趋势" />
        </div>
      ) : view === 'ranking' ? (
        !topNodes.length ? (
          <EmptyStates
            headingLevel={3}
            variant={traffic ? 'empty' : 'unknown'}
            title={traffic ? '此时间范围暂无节点流量排行' : '流量尚未读取'}
          />
        ) : (
          <ul className="space-y-2.5">
            {topNodes.map((node, index) => {
              const totalBytes = BigInt(node.rx_bytes) + BigInt(node.tx_bytes);
              const quotaUsed =
                node.quota_used_bytes != null ? Number(node.quota_used_bytes) : undefined;
              const quotaLimit =
                node.quota_limit_bytes != null ? Number(node.quota_limit_bytes) : undefined;
              const quotaPercent =
                quotaUsed != null && quotaLimit != null && quotaLimit > 0
                  ? (quotaUsed / quotaLimit) * 100
                  : undefined;

              return (
                <li key={node.node_id}>
                  <Link
                    to={`/nodes/${encodeURIComponent(node.node_id)}`}
                    className="flex flex-col gap-2 rounded-(--radius-control) border border-border-subtle bg-surface-muted px-3.5 py-2.5 transition-colors hover:border-accent sm:flex-row sm:items-center sm:gap-4"
                  >
                    <div className="flex min-w-0 shrink-0 items-center gap-2.5 sm:w-44">
                      <span className="w-4 text-center text-(length:--text-xs) font-medium text-text-muted tabular-nums">
                        {index + 1}
                      </span>
                      {node.country_code ? (
                        <span
                          className={`fi fi-${node.country_code.toLowerCase()} shrink-0`}
                          aria-hidden="true"
                        />
                      ) : null}
                      <span className="truncate text-(length:--text-sm) font-medium">
                        {node.name}
                      </span>
                      {node.state === 'offline' ? (
                        <Badge tone="danger" size="sm">
                          离线
                        </Badge>
                      ) : null}
                    </div>
                    <div className="min-w-0 flex-1">
                      {quotaPercent != null ? (
                        <>
                          <div className="mb-1 flex items-center justify-between gap-2 text-(length:--text-xs) tabular-nums">
                            <span className="truncate text-text-secondary">
                              {node.quota_estimated ? '周期配额（估算）' : '周期配额'}{' '}
                              {formatTraffic(node.quota_used_bytes)} /{' '}
                              {formatTraffic(node.quota_limit_bytes)}
                            </span>
                            <span className="shrink-0 font-medium">{quotaPercent.toFixed(1)}%</span>
                          </div>
                          {!node.quota_estimated && (
                            <UsageBar value={quotaPercent} label={`${node.name} 流量配额使用率`} />
                          )}
                        </>
                      ) : (
                        <p className="text-(length:--text-xs) text-text-secondary tabular-nums">
                          {quotaLimit == null
                            ? '配额状态未知'
                            : quotaLimit === 0
                              ? '未配置流量配额'
                              : `周期配额 ${formatTraffic(node.quota_limit_bytes)}，用量未知`}
                        </p>
                      )}
                    </div>
                    <div className="flex shrink-0 items-center justify-between gap-2 sm:w-40 sm:justify-end">
                      <div className="text-(length:--text-xs) tabular-nums sm:text-right">
                        <p className="text-(length:--text-sm) font-medium">
                          {formatTraffic(totalBytes)}
                        </p>
                        <p className="text-text-muted">
                          ↓ {formatTraffic(node.rx_bytes)} / ↑ {formatTraffic(node.tx_bytes)}
                        </p>
                      </div>
                      <ChevronRight
                        size={14}
                        strokeWidth={1.75}
                        className="shrink-0 text-text-muted"
                        aria-hidden="true"
                      />
                    </div>
                  </Link>
                </li>
              );
            })}
          </ul>
        )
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
          height={210}
          minYSpan={4}
          categoryLabel="日期"
          formatValue={(value) => formatBytes(value)}
          formatTick={formatBytes}
          emptyLabel={traffic ? '此时间范围暂无流量记录' : '流量尚未读取'}
        />
      )}
    </section>
  );
}
