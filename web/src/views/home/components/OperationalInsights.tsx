import { ChevronRight } from 'lucide-react';
import { Link } from 'react-router';
import type { Overview } from '@/api/overview';
import { Badge } from '@/components/arc/badge/badge';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import InitialSkeleton from '@/components/initial-skeleton';
import { UsageBar } from '@/components/usage/UsageBar';
import { useQueryChoice } from '@/hooks/use-query-choice';
import { formatBytes } from '@/utils/byte-units';
import {
  clientFormatLabel,
  formatCompactTime,
  protocolMeta,
  taskStateMeta,
} from './overview-format';

const rightTabOptions = [
  { value: 'members', label: '成员额度' },
  { value: 'activity', label: '近期动态' },
];

type OperationalInsightsProps = {
  overview: Overview | undefined;
  awaitingStats: boolean;
  isAdmin: boolean;
};

export function OperationalInsights({
  overview,
  awaitingStats,
  isAdmin,
}: OperationalInsightsProps) {
  const [rightTab, setRightTab] = useQueryChoice('insight', 'members', ['members', 'activity']);
  const protocols = overview?.protocols ?? [];
  const totalServices = protocols.reduce((sum, item) => sum + item.count, 0);
  const relays = overview?.relays;
  const certs = overview?.certificates;
  const agents = overview?.agents;
  const unknownAgentVersions = agents ? agents.total - agents.up_to_date - agents.updatable : 0;
  const billing = overview?.billing;
  const tasks = overview?.tasks;
  const members = overview?.members;
  const recentTasks = overview?.recent_tasks ?? [];
  const recentAudit = overview?.recent_audit ?? [];

  const showMembersTab = isAdmin && rightTab === 'members';

  const taskTotal = tasks?.total ?? 0;
  const taskOkPct = taskTotal > 0 ? ((tasks?.succeeded ?? 0) / taskTotal) * 100 : 0;
  const taskActPct = taskTotal > 0 ? ((tasks?.active ?? 0) / taskTotal) * 100 : 0;
  const taskFailPct = taskTotal > 0 ? ((tasks?.failed ?? 0) / taskTotal) * 100 : 0;
  const nearestExpiry =
    certs?.nearest_days == null
      ? undefined
      : certs.expired > 0
        ? '已过期'
        : certs.nearest_days === 0
          ? '不足 1 天'
          : `剩 ${certs.nearest_days} 天`;

  return (
    <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
      {/* 卡片 1：协议与中转健康 */}
      <section
        aria-labelledby="proxy-health-heading"
        className="v-card flex min-w-0 flex-col justify-between gap-5 p-5"
      >
        <div>
          <div className="mb-4 flex items-start justify-between gap-2">
            <div>
              <h2 id="proxy-health-heading" className="text-(length:--text-base) font-medium">
                协议与中转健康
              </h2>
              <p className="mt-0.5 text-(length:--text-xs) text-text-secondary">
                授权节点代理协议分布与单跳中转状态
              </p>
            </div>
            <Link
              to="/proxy"
              className="inline-flex min-h-10 shrink-0 items-center text-(length:--text-xs) font-medium text-(--accent-strong) hover:underline sm:min-h-0"
            >
              管理代理
            </Link>
          </div>

          {awaitingStats ? (
            <InitialSkeleton lines={4} label="正在读取协议分布" />
          ) : !protocols.length ? (
            <p className="py-6 text-center text-(length:--text-xs) text-text-muted">
              {overview ? '当前尚无已配置的代理服务' : '协议分布尚未读取'}
            </p>
          ) : (
            <ul className="space-y-3">
              {protocols.slice(0, 5).map((item) => {
                const meta = protocolMeta(item.protocol);
                const pct = totalServices > 0 ? Math.round((item.count / totalServices) * 100) : 0;
                return (
                  <li key={item.protocol} className="space-y-1.5">
                    <div className="flex items-center justify-between gap-2 text-(length:--text-xs)">
                      <span className="flex min-w-0 items-center gap-2 font-medium">
                        <span
                          className="size-2 shrink-0 rounded-full"
                          style={{ backgroundColor: meta.color }}
                          aria-hidden="true"
                        />
                        <span className="truncate">{meta.label}</span>
                      </span>
                      <span className="shrink-0 tabular-nums">
                        <span className="font-medium">{item.count} 个</span>{' '}
                        <span className="text-text-muted">({pct}%)</span>
                      </span>
                    </div>
                    <div className="h-1.5 w-full overflow-hidden rounded-full bg-(--usage-track)">
                      <div
                        className="h-full rounded-full"
                        style={{ width: `${pct}%`, backgroundColor: meta.color }}
                      />
                    </div>
                  </li>
                );
              })}
            </ul>
          )}
        </div>

        <Link
          to="/proxy/relays"
          className="block rounded-(--radius-control) border border-border-subtle bg-surface-muted p-3.5 transition-colors hover:border-accent"
        >
          <div className="flex items-center justify-between gap-2">
            <span className="text-(length:--text-xs) font-medium">Realm 单跳中转</span>
            <div className="flex items-center gap-1.5 tabular-nums">
              {relays ? (
                <>
                  {relays.passed > 0 && (
                    <Badge tone="success" size="sm" pill>
                      {relays.passed} 通过
                    </Badge>
                  )}
                  {relays.failed > 0 && (
                    <Badge tone="danger" size="sm" pill>
                      {relays.failed} 异常
                    </Badge>
                  )}
                  {relays.passed === 0 && relays.failed === 0 && (
                    <Badge tone="neutral" size="sm" pill>
                      {relays.total} 条
                    </Badge>
                  )}
                </>
              ) : (
                <span className="text-(length:--text-xs) text-text-muted">—</span>
              )}
            </div>
          </div>
          <p className="mt-1.5 text-(length:--text-xs) text-text-secondary tabular-nums">
            {relays
              ? relays.note
                ? relays.note
                : relays.total === 0
                  ? '暂无已配置的单跳中转线路'
                  : `共 ${relays.total} 条，待验证 ${relays.pending} 条，已停用 ${relays.stopped} 条`
              : '中转状态尚未读取'}
          </p>
        </Link>
      </section>

      {/* 卡片 2：运维与资产周期 */}
      <section
        aria-labelledby="ops-lifecycle-heading"
        className="v-card flex min-w-0 flex-col justify-between gap-5 p-5"
      >
        <div>
          <div className="mb-4 flex items-start justify-between gap-2">
            <div>
              <h2 id="ops-lifecycle-heading" className="text-(length:--text-base) font-medium">
                运维与资产周期
              </h2>
              <p className="mt-0.5 text-(length:--text-xs) text-text-secondary">
                近 24 小时任务执行、证书周期与节点续费
              </p>
            </div>
            <Link
              to="/operations"
              className="inline-flex min-h-10 shrink-0 items-center text-(length:--text-xs) font-medium text-(--accent-strong) hover:underline sm:min-h-0"
            >
              任务中心
            </Link>
          </div>

          {awaitingStats ? (
            <InitialSkeleton lines={3} label="正在读取运维状态" />
          ) : (
            <div className="rounded-(--radius-control) border border-border-subtle bg-surface-muted p-3.5">
              <div className="flex items-baseline justify-between gap-2">
                <span className="text-(length:--text-xs) text-text-secondary">
                  近 24 小时任务成功率
                </span>
                <span className="font-title text-(length:--text-xl) font-medium tabular-nums">
                  {tasks?.success_rate != null ? `${tasks.success_rate.toFixed(1)} %` : '—'}
                </span>
              </div>
              <div className="mt-2.5 flex h-1.5 w-full gap-0.5 overflow-hidden rounded-full bg-(--usage-track)">
                {taskTotal > 0 && (
                  <>
                    <span
                      style={{ width: `${taskOkPct}%`, backgroundColor: 'var(--success)' }}
                      aria-hidden="true"
                    />
                    <span
                      style={{ width: `${taskActPct}%`, backgroundColor: 'var(--info)' }}
                      aria-hidden="true"
                    />
                    <span
                      style={{ width: `${taskFailPct}%`, backgroundColor: 'var(--danger)' }}
                      aria-hidden="true"
                    />
                  </>
                )}
              </div>
              <div className="mt-2 flex items-center justify-between gap-2 text-(length:--text-xs) text-text-secondary tabular-nums">
                <span>总计 {taskTotal} 次</span>
                <span>
                  成功 {tasks?.succeeded ?? 0} / 进行中 {tasks?.active ?? 0} / 失败{' '}
                  {tasks?.failed ?? 0}
                </span>
              </div>
            </div>
          )}
        </div>

        {!awaitingStats && (
          <div className="space-y-2">
            <Link
              to="/proxy/certificates"
              className="flex items-center justify-between gap-3 rounded-(--radius-control) border border-border-subtle bg-surface-muted px-3.5 py-2.5 transition-colors hover:border-accent"
            >
              <div className="min-w-0">
                <p className="text-(length:--text-xs) font-medium">集中证书</p>
                <p className="mt-0.5 truncate text-(length:--text-xs) text-text-secondary tabular-nums">
                  {certs
                    ? certs.total === 0
                      ? '尚未纳管集中证书'
                      : certs.nearest_name && nearestExpiry
                        ? `最近到期 ${certs.nearest_name}（${nearestExpiry}）`
                        : `共纳管 ${certs.total} 张有效证书`
                    : '证书状态未知'}
                </p>
              </div>
              <Badge
                tone={
                  !certs || certs.total === 0
                    ? 'neutral'
                    : certs.expired > 0
                      ? 'danger'
                      : certs.expiring_soon > 0 || certs.scan_error_count > 0
                        ? 'warning'
                        : 'success'
                }
                size="sm"
                pill
                className="shrink-0 tabular-nums"
              >
                {certs
                  ? certs.expired > 0
                    ? `${certs.expired} 已过期`
                    : certs.expiring_soon > 0
                      ? `${certs.expiring_soon} 临期`
                      : `${certs.total} 张`
                  : '—'}
              </Badge>
            </Link>

            <Link
              to="/nodes"
              className="flex items-center justify-between gap-3 rounded-(--radius-control) border border-border-subtle bg-surface-muted px-3.5 py-2.5 transition-colors hover:border-accent"
            >
              <div className="min-w-0">
                <p className="text-(length:--text-xs) font-medium">Agent 版本</p>
                <p className="mt-0.5 truncate text-(length:--text-xs) text-text-secondary tabular-nums">
                  {agents
                    ? agents.total === 0
                      ? '接入节点后自动检查版本覆盖'
                      : agents.updatable > 0 && agents.latest_version
                        ? `${agents.updatable} 台可升级至 ${agents.latest_version}${unknownAgentVersions > 0 ? ` / ${unknownAgentVersions} 台版本状态未知` : ''}`
                        : unknownAgentVersions > 0
                          ? `${unknownAgentVersions} 台版本状态未知`
                          : '已注册节点版本同步良好'
                    : '版本状态未知'}
                </p>
              </div>
              <Badge
                tone={
                  !agents || agents.total === 0
                    ? 'neutral'
                    : unknownAgentVersions > 0
                      ? 'neutral'
                      : agents.updatable > 0
                        ? 'info'
                        : 'success'
                }
                size="sm"
                pill
                className="shrink-0 tabular-nums"
              >
                {agents ? `${agents.up_to_date}/${agents.total}` : '—'}
              </Badge>
            </Link>

            <Link
              to="/nodes"
              className="flex items-center justify-between gap-3 rounded-(--radius-control) border border-border-subtle bg-surface-muted px-3.5 py-2.5 transition-colors hover:border-accent"
            >
              <div className="min-w-0">
                <p className="text-(length:--text-xs) font-medium">节点续费</p>
                <p className="mt-0.5 truncate text-(length:--text-xs) text-text-secondary tabular-nums">
                  {billing
                    ? billing.tracked_nodes === 0
                      ? '尚未为节点设置到期日'
                      : `已跟踪 ${billing.tracked_nodes} 台节点的租期`
                    : '续费状态未知'}
                </p>
              </div>
              <Badge
                tone={
                  !billing || billing.tracked_nodes === 0
                    ? 'neutral'
                    : billing.expired > 0
                      ? 'danger'
                      : billing.expiring_7d > 0
                        ? 'warning'
                        : 'success'
                }
                size="sm"
                pill
                className="shrink-0 tabular-nums"
              >
                {billing
                  ? billing.expired > 0
                    ? `${billing.expired} 已到期`
                    : billing.expiring_7d > 0
                      ? `${billing.expiring_7d} 台 7 天内`
                      : '均正常'
                  : '—'}
              </Badge>
            </Link>
          </div>
        )}
      </section>

      {/* 卡片 3：订阅额度与近期动态（非管理员自动仅展示近期任务） */}
      <section
        aria-labelledby="activity-panel-heading"
        className="v-card flex min-w-0 flex-col justify-between gap-4 p-5 md:col-span-2 xl:col-span-1"
      >
        <div>
          <div className="mb-4 flex flex-wrap items-start justify-between gap-2">
            <div>
              <h2 id="activity-panel-heading" className="text-(length:--text-base) font-medium">
                {isAdmin ? '订阅与控制面动态' : '近期任务动态'}
              </h2>
              <p className="mt-0.5 text-(length:--text-xs) text-text-secondary">
                {showMembersTab
                  ? '成员配额高水位排行与 24 小时订阅拉取'
                  : isAdmin
                    ? '近期控制面审计操作与状态记录'
                    : '全网最近提交的异步任务执行记录'}
              </p>
            </div>
            {isAdmin && (
              <SegmentedControl
                label="订阅与动态视角"
                value={rightTab}
                onValueChange={(next) => setRightTab(next as 'members' | 'activity')}
                options={rightTabOptions}
              />
            )}
          </div>

          {awaitingStats ? (
            <InitialSkeleton lines={4} label="正在读取控制面动态" />
          ) : showMembersTab ? (
            !members?.top_members.length ? (
              <p className="py-8 text-center text-(length:--text-xs) text-text-muted">
                {members ? '尚无订阅成员用量记录' : '成员统计尚未读取'}
              </p>
            ) : (
              <ul className="space-y-3">
                {members.top_members.slice(0, 4).map((member) => {
                  const pct =
                    member.limit_bytes > 0
                      ? Math.min((member.used_bytes / member.limit_bytes) * 100, 100)
                      : undefined;
                  return (
                    <li key={`${member.id}-${member.kind}`} className="space-y-1.5">
                      <div className="flex items-center justify-between gap-2 text-(length:--text-xs)">
                        <div className="flex min-w-0 items-center gap-2">
                          <Link
                            className="truncate font-medium hover:text-(--accent-strong) hover:underline max-sm:-my-1 max-sm:py-3"
                            to={`/subscriptions/members/${encodeURIComponent(member.id)}?tab=quota`}
                          >
                            {member.username}
                          </Link>
                          {member.status !== 'active' ? (
                            <Badge tone="danger" size="sm" pill>
                              {member.status === 'expired' ? '已过期' : '已耗尽'}
                            </Badge>
                          ) : null}
                        </div>
                        <span className="shrink-0 text-text-secondary tabular-nums">
                          {formatBytes(member.used_bytes)}
                          {member.limit_bytes > 0
                            ? ` / ${formatBytes(member.limit_bytes)}`
                            : ' / 不限'}
                        </span>
                      </div>
                      {pct != null ? (
                        <UsageBar value={pct} label={`${member.username} 配额使用率`} />
                      ) : (
                        <div className="h-1.5 w-full rounded-full bg-(--usage-track)" />
                      )}
                    </li>
                  );
                })}
              </ul>
            )
          ) : isAdmin ? (
            !recentAudit.length ? (
              <p className="py-8 text-center text-(length:--text-xs) text-text-muted">
                暂无近期审计记录
              </p>
            ) : (
              <ul className="space-y-2">
                {recentAudit.map((entry) => (
                  <li
                    key={entry.id}
                    className="flex items-start justify-between gap-3 rounded-(--radius-control) border border-border-subtle bg-surface-muted px-3.5 py-2.5"
                  >
                    <div className="min-w-0">
                      <p className="truncate text-(length:--text-xs) font-medium">
                        <Link
                          to={`/operations/audit-logs?record=${encodeURIComponent(entry.id)}`}
                          className="hover:text-accent hover:underline"
                        >
                          {entry.action_label}
                        </Link>
                      </p>
                      <p className="mt-0.5 truncate text-(length:--text-xs) text-text-secondary">
                        {entry.actor || '系统'}
                        {entry.resource_type ? ` / ${entry.resource_type}` : ''}
                      </p>
                    </div>
                    <span className="shrink-0 text-(length:--text-xs) text-text-muted tabular-nums">
                      {formatCompactTime(entry.created_at)}
                    </span>
                  </li>
                ))}
              </ul>
            )
          ) : !recentTasks.length ? (
            <p className="py-8 text-center text-(length:--text-xs) text-text-muted">
              暂无近期任务记录
            </p>
          ) : (
            <ul className="space-y-2">
              {recentTasks.map((task) => {
                const status = taskStateMeta(task.state, task.relay_probe);
                return (
                  <li
                    key={task.id}
                    className="flex items-center justify-between gap-3 rounded-(--radius-control) border border-border-subtle bg-surface-muted px-3.5 py-2.5"
                  >
                    <div className="min-w-0">
                      <p className="truncate text-(length:--text-xs) font-medium">
                        <Link
                          to={`/operations/tasks?task=${encodeURIComponent(task.id)}`}
                          className="hover:text-accent hover:underline"
                        >
                          {task.operation_name}
                        </Link>
                      </p>
                      <p className="mt-0.5 truncate text-(length:--text-xs) text-text-secondary tabular-nums">
                        {task.node_name} {formatCompactTime(task.updated_at)}
                      </p>
                    </div>
                    <Badge tone={status.tone} size="sm" pill className="shrink-0">
                      {status.label}
                    </Badge>
                  </li>
                );
              })}
            </ul>
          )}
        </div>

        {!awaitingStats && showMembersTab && members ? (
          <Link
            to="/subscriptions"
            className="block rounded-(--radius-control) border border-border-subtle bg-surface-muted p-3.5 transition-colors hover:border-accent"
          >
            <div className="flex items-center justify-between gap-2 text-(length:--text-xs) tabular-nums">
              <span className="text-text-secondary">
                近 24 小时订阅拉取{members.fetches_24h_partial ? '（部分）' : ''}
              </span>
              <span className="font-medium">
                {members.fetches_24h} 次 / 累计 {formatBytes(members.total_used_bytes)}
              </span>
            </div>
            {members.clients.length > 0 && (
              <div className="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-(length:--text-xs) text-text-muted tabular-nums">
                {members.clients.slice(0, 4).map((client) => {
                  const pct =
                    members.fetches_24h > 0
                      ? Math.round((client.count / members.fetches_24h) * 100)
                      : 0;
                  return (
                    <span key={client.format}>
                      {clientFormatLabel(client.format)} {pct}%
                    </span>
                  );
                })}
              </div>
            )}
          </Link>
        ) : !awaitingStats ? (
          <Link
            to={isAdmin ? '/operations/audit-logs' : '/operations'}
            className="inline-flex items-center justify-center gap-1 rounded-(--radius-control) border border-border-subtle bg-surface-muted py-2 text-(length:--text-xs) font-medium text-accent transition-colors hover:border-accent"
          >
            {isAdmin ? '查看完整审计日志' : '前往任务中心'}
            <ChevronRight size={14} strokeWidth={1.75} aria-hidden="true" />
          </Link>
        ) : null}
      </section>
    </div>
  );
}
