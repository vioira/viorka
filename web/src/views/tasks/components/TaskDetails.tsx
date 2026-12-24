import { Copy, ScanSearch } from 'lucide-react';
import { Fragment, useEffect, useId, useRef, useState } from 'react';
import { Link } from 'react-router';
import type { Session } from '@/api/auth';
import { ApiError, apiRequest } from '@/api/client';
import { inspectNode } from '@/api/node-tasks';
import { engineStages } from '@/api/task-diagnostics';
import { getTask, inspectTaskEngine, parseTask, type TaskRecord } from '@/api/tasks';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogClose, DialogContent } from '@/components/arc/dialog/dialog';
import { useCopyFeedback } from '@/components/arc/lib/use-copy-feedback';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { RefreshButton } from '@/components/refresh-button';
import { useRealtimeConnection, useServerEvent } from '@/hooks/realtime';
import { formatSoftwareVersion } from '@/utils/software-version';
import { calibrationReceipt, inspectedEngineStatus, taskFinished } from '../task-display';
import { useUpdateEligibility } from '../use-update-eligibility';
import TaskStatus from './TaskStatus';
import TaskTime from './TaskTime';
import TaskTimeline from './TaskTimeline';

const signedBytes = new Intl.NumberFormat('zh-CN', { signDisplay: 'exceptZero' });

export default function TaskDetails({
  id,
  session,
  onCreated,
}: {
  id: string;
  session: Session;
  onCreated: (id: string) => void;
}) {
  const { connected, generation } = useRealtimeConnection();
  const liveVersion = useRef(0);
  const [task, setTask] = useState<TaskRecord | null>(null);
  const [loading, setLoading] = useState(true);
  const [fresh, setFresh] = useState(false);
  const [retry, setRetry] = useState(0);
  const [busy, setBusy] = useState(false);
  const locked = useRef(false);
  const [confirmation, setConfirmation] = useState<TaskRecord | null>(null);
  const key = useRef<string | null>(null);
  const toastId = useId();
  const { copy } = useCopyFeedback();
  const { toast, dismiss } = useToastStack();
  useServerEvent(
    (event) => {
      if (event.type === 'disconnected') {
        setFresh(false);
        setConfirmation(null);
        return;
      }
      if (
        event.type !== 'change' ||
        event.change.kind !== 'tasks' ||
        (event.change.task_id && event.change.task_id !== id)
      )
        return;
      if (!event.change.task || event.change.task.id !== id) {
        setFresh(false);
        setRetry((n) => n + 1);
        return;
      }
      const next = parseTask(event.change.task);
      liveVersion.current++;
      setTask(next);
      setFresh(true);
      setLoading(false);
      dismiss(toastId);
    },
    [{ kind: 'tasks', task_id: id }],
  );
  useEffect(() => {
    // The socket flushes queued RPCs before emitting ready. Read once per connection
    // instead of queueing a detail request and sending another on the first ready.
    void generation;
    if (!connected) return;
    const version = liveVersion.current;
    const controller = new AbortController();
    void retry;
    async function load() {
      try {
        const result = await getTask(id, controller.signal);
        if (controller.signal.aborted || version !== liveVersion.current) return;
        setTask(result);
        setFresh(true);
        dismiss(toastId);
      } catch (cause) {
        if (controller.signal.aborted || version !== liveVersion.current) return;
        setFresh(false);
        const status = cause instanceof ApiError ? cause.status : undefined;
        if (status === 401 || status === 403 || status === 404) setTask(null);
        toast({
          id: toastId,
          type: 'error',
          title:
            status === 404
              ? '未找到任务，请核对任务 ID。'
              : status === 403
                ? '无权查看此任务，请联系管理员。'
                : '任务详情读取失败',
          description:
            status === 404 || status === 403
              ? undefined
              : cause instanceof Error
                ? cause.message
                : '请刷新详情重试。',
        });
      } finally {
        if (!controller.signal.aborted) setLoading(false);
      }
    }
    setLoading(true);
    // Let the queued change subscription reach the socket before the initial read.
    queueMicrotask(() => {
      if (!controller.signal.aborted) void load();
    });
    return () => controller.abort();
  }, [connected, generation, id, retry, toastId, toast, dismiss]);
  useEffect(() => () => dismiss(toastId), [dismiss, toastId]);
  async function copyKey() {
    if (!task) return;
    const copied = await copy(task.idempotency_key);
    toast({
      id: `${toastId}-copy`,
      type: copied ? 'success' : 'error',
      title: copied ? '已复制任务幂等键' : '复制失败，请从任务载荷中手动复制。',
    });
  }
  async function recheck() {
    if (
      task?.state !== 'failed' ||
      !fresh ||
      loading ||
      !connected ||
      locked.current ||
      session.user.role === 'viewer' ||
      (!task.inspect_engine_id && task.operation !== 'node.inspect')
    )
      return;
    locked.current = true;
    setBusy(true);
    key.current ??= crypto.randomUUID();
    try {
      const created = task.inspect_engine_id
        ? await inspectTaskEngine(task, session, key.current)
        : await inspectNode(task.node_id, session, key.current);
      key.current = null;
      dismiss(`${toastId}-create`);
      toast({
        id: `${toastId}-created`,
        type: 'success',
        title: '已提交只读检查任务',
        description: '等待 Agent 回报检查结果。',
      });
      onCreated(created.id);
    } catch (cause) {
      if (cause instanceof Error && cause.name === 'AbortError') return;
      toast({
        id: `${toastId}-create`,
        type: 'error',
        title: '检查任务提交未确认',
        description: `${cause instanceof Error ? cause.message : '请重试。'} 再次提交将复用同一请求标识。`,
      });
    } finally {
      locked.current = false;
      setBusy(false);
    }
  }
  const update = useUpdateEligibility(task, session.user.role === 'admin', fresh && !loading);
  const forceFinish = Boolean(update.candidate);
  const queued =
    task?.state === 'queued' &&
    task.attempt === 0 &&
    (session.user.role === 'admin' ||
      (session.user.role === 'operator' && task.operation === 'node.inspect'));
  const canCancel = fresh && !loading && (queued || (forceFinish && !update.reason));
  useEffect(() => {
    if (!canCancel || confirmation !== task) setConfirmation(null);
  }, [canCancel, confirmation, task]);

  async function cancelTask() {
    if (!task || confirmation !== task || !canCancel || locked.current) return;
    locked.current = true;
    setBusy(true);
    try {
      if (forceFinish && !(await update.confirm())) {
        setConfirmation(null);
        return;
      }
      await apiRequest(`/tasks/${encodeURIComponent(task.id)}/cancel`, {
        method: 'POST',
        csrfToken: session.csrf_token,
        json: { force: !!forceFinish },
        responseType: 'void',
      });
      setConfirmation(null);
      setFresh(false);
      setRetry((v) => v + 1);
      toast({
        id: `${toastId}-cancel`,
        type: 'success',
        title: forceFinish ? '已结束等待，更新结果未知' : '任务已取消',
      });
    } catch (error) {
      if (error instanceof Error && error.name === 'AbortError') return;
      if (forceFinish || (error instanceof ApiError && error.status === 409)) {
        setConfirmation(null);
        setFresh(false);
        setRetry((n) => n + 1);
      }
      toast({
        id: `${toastId}-cancel`,
        type: 'error',
        title: '无法结束任务',
        description: error instanceof Error ? error.message : '请刷新后重试。',
      });
    } finally {
      locked.current = false;
      setBusy(false);
    }
  }
  const receipt = task && calibrationReceipt(task);
  const inspected = task && inspectedEngineStatus(task);
  const canCheck =
    task?.state === 'failed' && (task.operation === 'node.inspect' || task.inspect_engine_id);
  return (
    <div aria-busy={loading} className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        {task ? (
          <TaskStatus
            state={task.state}
            errorCode={task.error_code}
            blockedReason={task.blocked_reason}
            diagnostic={task.diagnostic}
            updateDiagnostic={task.update_diagnostic}
            relayProbe={task.relay_probe}
          />
        ) : (
          <p className="text-text-secondary">任务尚未读取</p>
        )}
        <RefreshButton
          label="刷新详情"
          loading={loading}
          disabled={!connected || loading || busy}
          onClick={() => setRetry((n) => n + 1)}
        />
      </div>
      <p role="status" className="text-(length:--text-xs) text-text-secondary">
        {!connected
          ? '连接中断，等待重连'
          : loading
            ? '正在读取任务详情…'
            : !fresh
              ? '详情尚未同步'
              : '详情已同步'}
      </p>
      <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-3">
        <dt className="text-text-secondary">任务 ID</dt>
        <dd className="wrap-anywhere font-mono">{id}</dd>
        <dt className="text-text-secondary">任务类型</dt>
        <dd>{task?.operation_name ?? '未知'}</dd>
        {task?.relay_probe && (
          <>
            <dt className="text-text-secondary">触发方式</dt>
            <dd>
              {
                {
                  auto: '自动探测',
                  manual: '手动探测',
                  legacy_auto: '自动探测（根据历史记录推断）',
                  legacy: '历史记录未注明',
                }[task.relay_probe.source]
              }
            </dd>
          </>
        )}
        {inspected && (
          <>
            <dt className="text-text-secondary">检查时状态</dt>
            <dd className="wrap-anywhere">{inspected}</dd>
          </>
        )}
        {receipt && (
          <>
            <dt className="text-text-secondary">周期开始</dt>
            <dd>
              <TaskTime value={receipt.after.period_start} />
            </dd>
            {(
              [
                ['下行', 'rx_bytes'],
                ['上行', 'tx_bytes'],
              ] as const
            ).map(([label, field]) => (
              <Fragment key={field}>
                <dt className="text-text-secondary">{label}校准</dt>
                <dd className="wrap-anywhere tabular-nums">
                  {BigInt(receipt.before[field]).toLocaleString('zh-CN')} B →{' '}
                  {BigInt(receipt.after[field]).toLocaleString('zh-CN')} B
                  <span className="block text-text-secondary">
                    差值{' '}
                    {signedBytes.format(
                      BigInt(receipt.after[field]) - BigInt(receipt.before[field]),
                    )}{' '}
                    B
                  </span>
                </dd>
              </Fragment>
            ))}
          </>
        )}
        {task?.agent_update && (
          <>
            <dt className="text-text-secondary">更新方式</dt>
            <dd>
              {{ auto: '自动更新', manual: '手动更新', rollout: '分批升级' }[
                task.agent_update.source
              ] ?? '未知'}
            </dd>
            <dt className="text-text-secondary">版本变更</dt>
            <dd>
              {formatSoftwareVersion(task.agent_update.from)} →{' '}
              {formatSoftwareVersion(task.agent_update.target.version)}
            </dd>
            <dt className="text-text-secondary">SHA-256</dt>
            <dd className="wrap-anywhere font-mono">{task.agent_update.target.sha256}</dd>
          </>
        )}
        <dt className="text-text-secondary">目标节点</dt>
        <dd className="wrap-anywhere">
          {task ? (
            <Link
              className="text-foreground underline underline-offset-4"
              to={`/nodes/${encodeURIComponent(task.node_id)}`}
            >
              {task.node_name || task.node_id}
            </Link>
          ) : (
            '未知'
          )}
          {task && (
            <span className="mt-1 block font-mono text-(length:--text-xs) text-text-secondary">
              {task.node_id}
            </span>
          )}
        </dd>
        <dt className="text-text-secondary">尝试次数</dt>
        <dd className="tabular-nums">{task ? `${task.attempt} / ${task.max_attempts}` : '未知'}</dd>
        {task && !taskFinished(task) && (
          <>
            <dt className="text-text-secondary">最后更新</dt>
            <dd className="wrap-anywhere">
              <TaskTime value={task.updated_at} />
            </dd>
          </>
        )}
        <dt className="text-text-secondary">截止时间</dt>
        <dd className="wrap-anywhere">{task ? <TaskTime value={task.deadline_at} /> : '未知'}</dd>
        {task?.state === 'failed' && task.diagnostic && (
          <>
            <dt className="text-text-secondary">
              {task.diagnostic.interrupted ? '中断阶段' : '失败阶段'}
            </dt>
            <dd>{engineStages[task.diagnostic.stage]}</dd>
            <dt className="text-text-secondary">具体原因</dt>
            <dd className="wrap-anywhere">{task.diagnostic.message}</dd>
            {task.diagnostic.http_status !== undefined && (
              <>
                <dt className="text-text-secondary">HTTP 状态</dt>
                <dd className="tabular-nums">{task.diagnostic.http_status}</dd>
              </>
            )}
            {task.diagnostic.exit_code !== undefined && (
              <>
                <dt className="text-text-secondary">退出码</dt>
                <dd className="tabular-nums">{task.diagnostic.exit_code}</dd>
              </>
            )}
          </>
        )}
      </dl>
      {task && <TaskTimeline task={task} />}
      {task && canCheck && (
        <div className="space-y-2">
          <Button
            variant="secondary"
            loading={busy}
            disabled={!connected || !fresh || loading || session.user.role === 'viewer'}
            onClick={recheck}
          >
            <ScanSearch size={16} aria-hidden="true" />
            {task.inspect_engine_id ? '核对引擎状态' : '重新检查节点'}
          </Button>
          <p className="text-(length:--text-xs) text-text-secondary">
            {session.user.role === 'viewer'
              ? '只读用户不能提交检查任务。'
              : task.inspect_engine_id
                ? '原任务结果未知。将单独检查当前引擎状态，保留原记录，不会重放原操作。需要该节点的引擎管理权限。'
                : '重新检查会创建独立的只读任务，原失败记录保留。节点需要在截止前恢复连接才能执行。'}
          </p>
        </div>
      )}
      <section aria-labelledby={`${toastId}-payload`} className="space-y-3">
        <h3 id={`${toastId}-payload`} className="font-medium">
          任务载荷
        </h3>
        <pre className="max-h-80 overflow-auto rounded-(--radius-control) bg-surface-muted p-4 font-mono text-(length:--text-xs)">
          {task
            ? JSON.stringify(
                {
                  operation: task.operation,
                  node_id: task.node_id,
                  idempotency_key: task.idempotency_key,
                  attempt: task.attempt,
                  deadline_at: task.deadline_at,
                },
                null,
                2,
              )
            : '尚未读取'}
        </pre>
      </section>
      <section aria-labelledby={`${toastId}-result`} className="space-y-3">
        <h3 id={`${toastId}-result`} className="font-medium">
          执行结果
        </h3>
        <pre className="max-h-80 overflow-auto rounded-(--radius-control) bg-surface-muted p-4 font-mono text-(length:--text-xs)">
          {task?.result != null
            ? JSON.stringify(task.result, null, 2)
            : task?.error_code
              ? JSON.stringify({ error_code: task.error_code }, null, 2)
              : '尚无 Agent 结果回报'}
        </pre>
      </section>
      <div className="flex flex-wrap gap-3">
        <Button variant="secondary" disabled={!task} onClick={copyKey}>
          <Copy size={16} aria-hidden="true" />
          复制幂等键
        </Button>
        {(queued || forceFinish) && (
          <Button
            variant="danger"
            disabled={!canCancel || busy}
            onClick={() => setConfirmation(task)}
          >
            {forceFinish ? '结束更新等待' : '取消任务'}
          </Button>
        )}
        {forceFinish && update.reason && (
          <p role="status" className="self-center text-(length:--text-xs) text-text-secondary">
            {update.reason}
          </p>
        )}
        <Dialog
          open={!!confirmation && confirmation === task && canCancel}
          onOpenChange={(v) => {
            if (!busy && !v) setConfirmation(null);
          }}
        >
          <DialogContent
            title={forceFinish ? '结束更新结果等待？' : '取消排队任务？'}
            description={
              forceFinish
                ? `节点 ${task?.node_name || task?.node_id} 的更新已超期且管理连接已断开。结束等待将解除任务锁定，记录为更新结果未知。Agent 仍可能完成更新。`
                : `任务 ${id} 将从待派发队列移除。`
            }
            footer={
              <>
                <DialogClose asChild>
                  <Button variant="secondary" disabled={busy}>
                    返回
                  </Button>
                </DialogClose>
                <Button
                  variant="danger"
                  disabled={!canCancel || busy}
                  loading={busy}
                  onClick={cancelTask}
                >
                  {forceFinish ? '结束等待' : '取消任务'}
                </Button>
              </>
            }
          />
        </Dialog>
      </div>
    </div>
  );
}
