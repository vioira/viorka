import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { Link } from 'react-router';
import {
  controlAgentRollout,
  getAgentRollout,
  type Rollout,
  type RolloutRequest,
  type RolloutStatus,
  type RolloutTarget,
  startAgentRollout,
} from '@/api/agent-rollout';
import type { Session } from '@/api/auth';
import { taskStates } from '@/api/node-tasks';
import type { NodeListItem } from '@/api/nodes';
import type { Category } from '@/api/public-status';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { Drawer, DrawerContent } from '@/components/arc/drawer/drawer';
import { Input } from '@/components/arc/input/input';
import { SearchField } from '@/components/arc/search-field/search-field';
import { Select } from '@/components/arc/select/select';
import EmptyStates from '@/components/empty-states';
import InitialSkeleton from '@/components/initial-skeleton';
import { RefreshButton } from '@/components/refresh-button';
import ScrollListEnd from '@/components/scroll-list-end';
import { useServerEvent } from '@/hooks/realtime';
import { useSharedClock } from '@/hooks/use-clock';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import { nodeGroup } from '../node-filters';

const reasons: Record<string, string> = {
  update_result_unknown: '升级结果未知，请核对实际运行版本和任务回执。',
  update_rolled_back: '新版启动失败，Agent 已回滚到旧版。',
  update_rollback_failed: '回滚失败，请登录节点检查 Agent 服务。',
  update_failed: '升级失败，请查看任务详情。',
  receipt_timeout: '任务超过执行期限，等待核对结果。',
  deadline_exceeded: '升级任务已超时。',
  telemetry_disabled: 'Panel 已关闭 Telemetry v3，请先恢复遥测再继续升级。',
  health_lost: '首批节点心跳或遥测已过期，请检查后继续。',
  health_timeout: '升级后 10 分钟内未确认心跳和遥测恢复。',
  window_closed: '维护窗口已结束，剩余节点需要另建计划。',
  task_failed: '升级任务未成功，请核对任务详情。',
  node_changed: '节点身份、架构、连接或运行版本已变化。',
  target_unavailable: '节点离线、更新能力不可用或版本摘要已变化，请核对目标。',
  admin_changed: '创建者已失去管理权限，请由管理员复核。',
};
const memberStates: Record<string, string> = {
  ...taskStates,
  pending: '待升级',
  observing: '观察中',
  recovered: '已恢复',
  missing: '任务记录缺失',
};
const planStates = { running: '进行中', paused: '已暂停', completed: '已完成', stopped: '已停止' };
const displayTime = (iso: string) => new Date(iso).toLocaleString('zh-CN', { hour12: false });

export function RolloutProgress({
  plan,
  names,
  now,
}: {
  plan: Rollout;
  names: Map<string, NodeListItem>;
  now: number;
}) {
  const scheduled = plan.state === 'running' && Date.parse(plan.starts_at) > now;
  return (
    <section className="space-y-3 tabular-nums">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="font-medium text-(length:--text-base)">
          Agent {plan.nodes[0]?.target.version}
        </h3>
        <Badge
          tone={
            plan.state === 'paused' ? 'warning' : plan.state === 'completed' ? 'success' : 'neutral'
          }
        >
          {scheduled ? '等待维护窗口' : planStates[plan.state]}
        </Badge>
      </div>
      <p aria-live="polite" className="text-text-secondary">
        已恢复 {plan.nodes.filter((n) => n.state === 'recovered').length} / {plan.nodes.length}{' '}
        台，最多并发 {plan.concurrency} 台
      </p>
      <p className="text-(length:--text-xs) text-text-secondary">
        {displayTime(plan.starts_at)} 至 {displayTime(plan.ends_at)}
      </p>
      {plan.reason && (
        <p className="text-(--status-warning-text)">
          {reasons[plan.reason] ?? '计划已暂停，请检查升级任务。'}
        </p>
      )}
      <ul className="divide-y divide-border-subtle">
        {plan.nodes.map((n) => (
          <li className="space-y-2 py-3" key={n.node_id}>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="min-w-0 wrap-anywhere">
                {names.get(n.node_id)?.name || n.node_id}{' '}
                {n.canary && <Badge size="sm">首批</Badge>}
              </span>
              {n.task_id ? (
                <Link
                  className="text-accent-strong underline underline-offset-4"
                  to={`/operations/tasks?task=${encodeURIComponent(n.task_id)}`}
                >
                  {memberStates[n.state] ?? '查看任务'}
                </Link>
              ) : (
                <span>{plan.state === 'stopped' ? '未派发' : '待升级'}</span>
              )}
            </div>
            {(n.state === 'observing' || n.state === 'recovered') && (
              <p className="text-(length:--text-xs) text-text-secondary">
                心跳 {n.heartbeat_at ? displayTime(n.heartbeat_at) : '等待恢复'}
                <br />
                遥测 {n.telemetry_at ? displayTime(n.telemetry_at) : '等待恢复'}
              </p>
            )}
            {n.error_code && (
              <p className="text-(length:--text-xs) text-text-secondary">
                {reasons[n.error_code] ?? '请查看任务详情'}
              </p>
            )}
          </li>
        ))}
      </ul>
    </section>
  );
}

type Confirmation =
  | { action: 'start'; request: RolloutRequest }
  | { action: 'stop' | 'resume'; plan: Rollout };
type Props = {
  open: boolean;
  onOpenChange: (next: boolean) => void;
  session: Session;
  nodes: NodeListItem[];
  categories: Category[];
};
export default function AgentRollout({ open, onOpenChange, session, nodes, categories }: Props) {
  const [data, setData] = useState<RolloutStatus>();
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState(false);
  const request = useRef<AbortController | null>(null);
  const [, report] = useToastFeedback('error', 'agent-rollout');
  const [, notify] = useToastFeedback('success');
  const [confirm, setConfirm] = useState<Confirmation>();
  const [group, setGroup] = useState('all');
  const [arch, setArch] = useState('all');
  const [query, setQuery] = useState('');
  const [visible, setVisible] = useState(20);
  const [selected, setSelected] = useState<RolloutTarget[]>([]);
  const [starts, setStarts] = useState('');
  const [ends, setEnds] = useState('');
  const [limit, setLimit] = useState('1');
  const form = useId();
  const now = useSharedClock(15000, open);
  const plan = data?.plan;
  const active = plan?.state === 'running' || plan?.state === 'paused';
  const names = new Map(open ? nodes.map((n) => [n.id, n] as const) : []);
  const refresh = useCallback(async () => {
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setLoading(true);
    try {
      const next = await getAgentRollout(controller.signal);
      if (!controller.signal.aborted) {
        setData(next);
        report('');
      }
    } catch (e) {
      if (!controller.signal.aborted)
        report(e instanceof Error ? e.message : '读取升级计划失败，请刷新重试。');
    } finally {
      if (!controller.signal.aborted) setLoading(false);
    }
  }, [report]);
  const liveTasks =
    plan?.nodes.flatMap((n) =>
      n.task_id && ['queued', 'dispatched', 'accepted', 'running', 'failed'].includes(n.state)
        ? [{ kind: 'tasks', task_id: n.task_id }]
        : [],
    ) ?? [];
  useServerEvent(
    (event) => {
      if (!open || busy) return;
      if (
        event.type === 'ready' ||
        (event.type === 'change' &&
          (event.change.kind === 'agent.rollout' ||
            (event.change.kind === 'tasks' &&
              liveTasks.some((t) => t.task_id === event.change.task_id))))
      )
        void refresh();
    },
    open ? [{ kind: 'agent.rollout', all: true }, ...liveTasks] : [],
  );
  useEffect(() => {
    if (open) void refresh();
    return () => request.current?.abort();
  }, [open, refresh]);

  const candidates = (open ? (data?.candidates ?? []) : []).filter((c) => {
    const n = names.get(c.node_id);
    return (
      n &&
      (arch === 'all' || arch === c.arch) &&
      (group === 'all' || (nodeGroup(n)?.id ?? 'none') === group) &&
      `${n.name} ${n.id}`.toLowerCase().includes(query.trim().toLowerCase())
    );
  });
  const canaries = selected.filter((n) => n.canary).length;
  const selectedIds = new Set(selected.map((n) => n.node_id));
  const choose = (target: RolloutTarget, checked: boolean) => {
    setSelected((prev) =>
      checked ? [...prev, target] : prev.filter((n) => n.node_id !== target.node_id),
    );
  };
  const review = () => {
    const start = new Date(starts),
      end = new Date(ends);
    if (
      !Number.isFinite(start.getTime()) ||
      !Number.isFinite(end.getTime()) ||
      end <= start ||
      end.getTime() <= Date.now() ||
      end.getTime() - start.getTime() > 7 * 86400000 ||
      end.getTime() > Date.now() + 90 * 86400000
    ) {
      report('请选择未来 90 天内结束、最长 7 天的有效维护窗口。');
      return;
    }
    if (
      !canaries ||
      selected.length > 100 ||
      !Number.isInteger(Number(limit)) ||
      Number(limit) < 1 ||
      Number(limit) > 10
    ) {
      report('请选择 1 至 100 台节点，指定首批节点并设置 1 至 10 台的并发数。');
      return;
    }
    if (
      !selected.every((n) =>
        data?.candidates.some(
          (c) =>
            c.node_id === n.node_id &&
            c.arch === n.arch &&
            c.target.version === n.target.version &&
            c.target.sha256 === n.target.sha256,
        ),
      )
    ) {
      report('已选节点或版本发生变化，请清空选择后重新核对。');
      return;
    }
    setConfirm({
      action: 'start',
      request: {
        starts_at: start.toISOString(),
        ends_at: end.toISOString(),
        concurrency: Number(limit),
        nodes: selected,
      },
    });
  };
  const submit = async () => {
    if (!confirm || busy) return;
    setBusy(true);
    request.current?.abort();
    setLoading(false);
    try {
      const result =
        confirm.action === 'start'
          ? await startAgentRollout(confirm.request, session.csrf_token)
          : await controlAgentRollout(confirm.plan.id, confirm.action, session.csrf_token);
      setData(result);
      report('');
      notify(
        confirm.action === 'start'
          ? '已提交分批升级计划'
          : confirm.action === 'stop'
            ? '已停止后续升级'
            : '已提交恢复计划请求',
      );
      setConfirm(undefined);
      setSelected([]);
      setStarts('');
      setEnds('');
    } catch (e) {
      report(e instanceof Error ? e.message : '提交失败，请刷新并核对升级计划。');
      setConfirm(undefined);
    } finally {
      setBusy(false);
    }
  };
  const retry =
    plan?.state === 'paused' &&
    Date.parse(plan.ends_at) > now &&
    !plan.nodes.some((n) => ['failed', 'missing', 'cancelled', 'rolled_back'].includes(n.state));
  const count =
    confirm?.action === 'start' ? confirm.request.nodes.length : confirm?.plan.nodes.length;
  return (
    <Drawer
      open={open}
      onOpenChange={(next) => {
        if (!busy) {
          onOpenChange(next);
          if (!next) setConfirm(undefined);
        }
      }}
    >
      <DrawerContent
        title="Agent 分批升级"
        description="每批升级成功后观察至少 60 秒，确认心跳和遥测恢复后再推进。"
        footer={
          <div className="flex flex-wrap items-center justify-between gap-2 tabular-nums">
            <RefreshButton
              label="刷新升级计划"
              loading={loading}
              disabled={loading || busy}
              onClick={() => void refresh()}
            />
            {active ? (
              <div className="flex flex-wrap gap-2">
                <Button
                  variant="secondary"
                  disabled={busy}
                  onClick={() => setConfirm({ action: 'stop', plan })}
                >
                  停止计划
                </Button>
                {retry && (
                  <Button disabled={busy} onClick={() => setConfirm({ action: 'resume', plan })}>
                    重新检查并继续
                  </Button>
                )}
              </div>
            ) : (
              <Button form={form} type="submit" disabled={busy || !data || !canaries}>
                核对计划（{selected.length}）
              </Button>
            )}
          </div>
        }
      >
        <div className="min-w-0 space-y-6 text-(length:--text-sm)">
          {!data ? (
            loading ? (
              <InitialSkeleton lines={5} label="正在读取升级计划" />
            ) : (
              <EmptyStates compact headingLevel={3} variant="unknown" title="升级计划尚未读取" />
            )
          ) : null}
          {plan &&
            (active ? (
              <RolloutProgress plan={plan} names={names} now={now} />
            ) : (
              <details>
                <summary className="cursor-pointer">
                  上次计划已{plan.state === 'completed' ? '完成' : '停止'}
                </summary>
                <RolloutProgress plan={plan} names={names} now={now} />
              </details>
            ))}
          {data &&
            !active &&
            (data.candidates.length === 0 ? (
              <EmptyStates
                compact
                headingLevel={3}
                variant="empty"
                title="暂无可升级节点"
                description="需要在线、支持自更新的 Linux 节点和有效的新版签名发行包。"
              />
            ) : (
              <form
                id={form}
                className="min-w-0 space-y-4 tabular-nums [&_label]:text-text-secondary! [&_[id$=-description]]:text-text-secondary! [&_input]:placeholder:text-text-secondary!"
                onSubmit={(e) => {
                  e.preventDefault();
                  review();
                }}
              >
                <div className="grid grid-cols-2 gap-3">
                  <Select
                    label="节点分组"
                    value={group}
                    onValueChange={setGroup}
                    options={[
                      { value: 'all', label: '全部分组' },
                      { value: 'none', label: '未分组' },
                      ...categories
                        .filter((c) => c.kind === 'group')
                        .map((c) => ({ value: c.id, label: c.name })),
                    ]}
                  />
                  <Select
                    label="CPU 架构"
                    value={arch}
                    onValueChange={setArch}
                    options={[
                      { value: 'all', label: '全部架构' },
                      { value: 'amd64', label: 'amd64' },
                      { value: 'arm64', label: 'arm64' },
                    ]}
                  />
                </div>
                <SearchField
                  label="搜索节点"
                  hideLabel
                  value={query}
                  onValueChange={setQuery}
                  placeholder="搜索节点名称或 ID"
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') e.preventDefault();
                  }}
                />
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <Button
                    type="button"
                    size="sm"
                    variant="secondary"
                    disabled={
                      !candidates.length ||
                      new Set([...selectedIds, ...candidates.map((n) => n.node_id)]).size > 100
                    }
                    onClick={() =>
                      setSelected([
                        ...selected,
                        ...candidates.filter((n) => !selectedIds.has(n.node_id)),
                      ])
                    }
                  >
                    选中匹配的 {candidates.length} 台
                  </Button>
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    disabled={!selected.length}
                    onClick={() => setSelected([])}
                  >
                    清空选择
                  </Button>
                </div>
                {candidates.length === 0 ? (
                  <EmptyStates
                    compact
                    headingLevel={3}
                    variant="no-results"
                    title="没有匹配的节点"
                    action={
                      <Button
                        type="button"
                        variant="secondary"
                        onClick={() => {
                          setGroup('all');
                          setArch('all');
                          setQuery('');
                        }}
                      >
                        清除筛选
                      </Button>
                    }
                  />
                ) : (
                  <ul
                    className="max-h-64 divide-y divide-border-subtle overflow-y-auto overscroll-contain px-1"
                    aria-label="可升级节点"
                  >
                    {candidates.slice(0, visible).map((c) => {
                      const n = names.get(c.node_id);
                      const name = n?.name || c.node_id;
                      const checked = selected.find((m) => m.node_id === c.node_id);
                      return (
                        <li
                          key={c.node_id}
                          className="flex min-w-0 items-center justify-between gap-2 py-2"
                        >
                          <div className="min-w-0 wrap-anywhere">
                            <Checkbox
                              label={name}
                              description={`${c.arch}  ${n?.agent_version} → ${c.target.version}`}
                              checked={!!checked}
                              disabled={!checked && selected.length >= 100}
                              onCheckedChange={(v) => choose(c, v === true)}
                            />
                          </div>
                          <div className="shrink-0">
                            <Checkbox
                              label="首批"
                              aria-label={`将${name}设为首批节点`}
                              checked={checked?.canary ?? false}
                              disabled={!checked}
                              onCheckedChange={(v) =>
                                setSelected(
                                  selected.map((m) =>
                                    m.node_id === c.node_id ? { ...m, canary: v === true } : m,
                                  ),
                                )
                              }
                            />
                          </div>
                        </li>
                      );
                    })}
                    <ScrollListEnd
                      as="li"
                      list={{
                        loadMore:
                          visible < candidates.length ? () => setVisible((v) => v + 20) : undefined,
                      }}
                    />
                  </ul>
                )}
                <p className="text-text-secondary">
                  已选 {selected.length} / 100 台，首批 {canaries} 台。至少指定 1 台首批节点。
                </p>
                <Input
                  label="最大并发节点数"
                  required
                  type="number"
                  min={1}
                  max={10}
                  value={limit}
                  onChange={(e) => setLimit(e.target.value)}
                />
                <Input
                  label="维护开始（本地时间）"
                  required
                  type="datetime-local"
                  value={starts}
                  onChange={(e) => setStarts(e.target.value)}
                />
                <Input
                  label="维护结束（本地时间）"
                  required
                  type="datetime-local"
                  value={ends}
                  onChange={(e) => setEnds(e.target.value)}
                  description="最长 7 天，结束后不再派发新升级。"
                />
              </form>
            ))}
        </div>
        <Dialog
          open={!!confirm}
          onOpenChange={(v) => {
            if (!v && !busy) setConfirm(undefined);
          }}
        >
          <DialogContent
            title={
              confirm?.action === 'stop'
                ? '停止分批升级'
                : confirm?.action === 'resume'
                  ? '重新检查并继续升级'
                  : '确认分批升级'
            }
            description={
              confirm?.action === 'stop'
                ? '未派发的升级将取消，已派发任务会继续执行。已选节点不会自动更新到该版本。'
                : '升级会重启 Agent，管理连接和监控可能短暂中断。失败或回滚会暂停后续批次。'
            }
            footer={
              <>
                <Button variant="secondary" disabled={busy} onClick={() => setConfirm(undefined)}>
                  取消
                </Button>
                <Button variant="danger" loading={busy} onClick={() => void submit()}>
                  {confirm?.action === 'stop'
                    ? '停止计划'
                    : confirm?.action === 'resume'
                      ? '继续升级'
                      : '提交升级计划'}
                </Button>
              </>
            }
          >
            {confirm && (
              <div className="space-y-3 text-(length:--text-sm) tabular-nums">
                {confirm.action === 'start' ? (
                  <>
                    <p>
                      {displayTime(confirm.request.starts_at)} 至{' '}
                      {displayTime(confirm.request.ends_at)}
                    </p>
                    <p>
                      共 {count} 台，首批 {canaries} 台，每批最多 {confirm.request.concurrency}{' '}
                      台。计划期间暂停所选节点的单独升级。停止计划后不会自动补升至该版本。
                    </p>
                    <ul className="space-y-2">
                      {confirm.request.nodes.map((n) => (
                        <li key={n.node_id} className="wrap-anywhere">
                          {n.canary ? '首批' : '后续'} / {names.get(n.node_id)?.name || n.node_id} /{' '}
                          {n.arch} / {n.target.version}
                        </li>
                      ))}
                    </ul>
                  </>
                ) : (
                  <p>
                    Agent {confirm.plan.nodes[0]?.target.version}，共 {count} 台节点
                  </p>
                )}
              </div>
            )}
          </DialogContent>
        </Dialog>
      </DrawerContent>
    </Drawer>
  );
}
