import type { Session } from './auth';
import { ApiError, apiRequest } from './client';
import {
  type EngineDiagnostic,
  parseEngineDiagnostic,
  type TaskRelayProbe,
  type UpdateDiagnostic,
  updateDiagnosticFromResult,
  validTaskProbe,
} from './task-diagnostics';

export const taskOperations = [
  { value: 'engine.apply', label: '应用引擎配置' },
  { value: 'engine.install', label: '安装引擎' },
  { value: 'engine.upgrade', label: '升级引擎' },
  { value: 'engine.start', label: '启动引擎' },
  { value: 'engine.stop', label: '停止引擎' },
  { value: 'engine.uninstall', label: '卸载引擎' },
  { value: 'engine.inspect', label: '检查引擎' },
  { value: 'relay.probe', label: '中转线路探测' },
  { value: 'engine.recover', label: '核对恢复引擎' },
  { value: 'engine.singbox.admission', label: '同步配额暂停与恢复' },
  { value: 'engine.singbox.users', label: '同步共享授权' },
  { value: 'node.inspect', label: '检查节点' },
  { value: 'agent.update', label: '更新 Agent' },
  { value: 'traffic.calibrate', label: '校准节点流量' },
] as const;

export const taskFilters = [
  { value: 'all', label: '全部状态' },
  { value: 'queued', label: '排队中' },
  { value: 'dispatched', label: '已派发' },
  { value: 'accepted', label: '已接收' },
  { value: 'running', label: '执行中' },
  { value: 'succeeded', label: '成功' },
  { value: 'failed', label: '失败' },
  { value: 'cancelled', label: '已取消' },
  { value: 'rolled_back', label: '已回滚' },
];
export type TaskAttemptEvent = {
  state: 'dispatched' | 'accepted' | 'running';
  attempt: number;
  recorded_at: string;
};
export type TaskRecord = {
  relay_probe?: TaskRelayProbe;
  agent_update?: {
    source: 'auto' | 'manual' | 'rollout';
    from: string;
    target: { version: string; sha256: string };
  };
  id: string;
  node_id: string;
  node_name: string;
  operation: string;
  operation_name: string;
  idempotency_key: string;
  state: string;
  attempt: number;
  attempt_events?: TaskAttemptEvent[];
  inspect_engine_id?: string;
  max_attempts: number;
  created_at: string;
  updated_at: string;
  deadline_at: string;
  error_code: string;
  blocked_reason?: string;
  diagnostic?: EngineDiagnostic;
  update_diagnostic?: UpdateDiagnostic;
  result: unknown;
};
export type TaskPage = { items: TaskRecord[]; total: number };
export type TaskSummary = {
  since: string;
  until: string;
  total: number;
  succeeded: number;
  failed: number;
  active: number;
  success_rate: number | null;
};
const timestamp = (value: unknown): value is string =>
  typeof value === 'string' && Number.isFinite(Date.parse(value));
const count = (value: unknown): value is number =>
  typeof value === 'number' && Number.isSafeInteger(value) && value >= 0;
function invalid(): never {
  throw new ApiError('任务响应格式无效，请刷新重试。', 'invalid-response');
}
const attemptStates = ['dispatched', 'accepted', 'running'];
function validAttemptEvents(events: TaskAttemptEvent[], attempts: number) {
  if (!Array.isArray(events)) return false;
  let previous = -1;
  for (const event of events) {
    if (
      !event ||
      !count(event.attempt) ||
      event.attempt < 1 ||
      event.attempt > attempts ||
      !timestamp(event.recorded_at)
    )
      return false;
    const index = attemptStates.indexOf(event.state);
    const order = event.attempt * attemptStates.length + index;
    if (index < 0 || order <= previous) return false;
    previous = order;
  }
  return true;
}
export function parseTask(value: unknown): TaskRecord {
  if (!value || typeof value !== 'object') return invalid();
  const task = value as TaskRecord;
  if (
    ![
      'id',
      'node_id',
      'node_name',
      'operation',
      'operation_name',
      'idempotency_key',
      'state',
      'error_code',
    ].every((key) => typeof (task as Record<string, unknown>)[key] === 'string') ||
    !task.id ||
    !task.node_id ||
    !task.operation ||
    !task.operation_name ||
    !validTaskProbe(task.operation, task.relay_probe) ||
    !task.idempotency_key ||
    !count(task.attempt) ||
    (task.attempt_events !== undefined && !validAttemptEvents(task.attempt_events, task.attempt)) ||
    (task.inspect_engine_id !== undefined &&
      (typeof task.inspect_engine_id !== 'string' ||
        !/^[A-Za-z0-9_-]{1,128}$/.test(task.inspect_engine_id) ||
        !task.operation.startsWith('engine.') ||
        task.state !== 'failed' ||
        task.attempt < 1)) ||
    !count(task.max_attempts) ||
    task.max_attempts < 1 ||
    !timestamp(task.created_at) ||
    !timestamp(task.updated_at) ||
    !timestamp(task.deadline_at) ||
    !Object.hasOwn(task, 'result')
  )
    return invalid();
  return {
    ...task,
    update_diagnostic: updateDiagnosticFromResult(task.result),
    diagnostic: parseEngineDiagnostic(task.result),
  };
}
export type TaskQueryFilters = {
  node_id?: string;
  operation?: string;
  q?: string;
  since?: string;
  until?: string;
};

export async function listTasks(
  state = 'all',
  pageIndex = 1,
  signal?: AbortSignal,
  filters: TaskQueryFilters = {},
  pageSize = 50,
): Promise<TaskPage> {
  const result = await apiRequest<TaskPage>('/tasks', {
    query: {
      state,
      pageIndex,
      pageSize,
      ...(filters.node_id ? { node_id: filters.node_id } : {}),
      ...(filters.operation ? { operation: filters.operation } : {}),
      ...(filters.q ? { q: filters.q } : {}),
      ...(filters.since ? { since: filters.since } : {}),
      ...(filters.until ? { until: filters.until } : {}),
    },
    signal,
  });
  return parseTaskPage(result);
}
export function parseTaskPage(value: unknown): TaskPage {
  const result = value as TaskPage;
  if (
    !result ||
    !Array.isArray(result.items) ||
    !Number.isSafeInteger(result.total) ||
    result.total < 0
  )
    return invalid();
  const items = result.items.map(parseTask);
  if (new Set(items.map((task) => task.id)).size !== items.length || items.length > result.total)
    return invalid();
  return { items, total: result.total };
}
export async function getTask(id: string, signal?: AbortSignal): Promise<TaskRecord> {
  const task = parseTask(await apiRequest(`/tasks/${id}`, { signal }));
  if (task.id !== id) return invalid();
  return task;
}

export async function inspectTaskEngine(task: TaskRecord, session: Session, key: string) {
  if (!task.inspect_engine_id || task.state !== 'failed' || session.user.role === 'viewer')
    return invalid();
  const created = parseTask(
    await apiRequest(`/engines/${encodeURIComponent(task.inspect_engine_id)}/actions`, {
      method: 'POST',
      csrfToken: session.csrf_token,
      json: { operation: 'engine.inspect', confirm: true, idempotency_key: key },
    }),
  );
  if (
    created.operation !== 'engine.inspect' ||
    created.node_id !== task.node_id ||
    created.idempotency_key !== key ||
    created.id === task.id
  )
    return invalid();
  return created;
}
export async function getTaskSummary(signal?: AbortSignal): Promise<TaskSummary> {
  const summary = await apiRequest<TaskSummary>('/tasks/summary', { signal });
  return parseTaskSummary(summary);
}
export function parseTaskSummary(value: unknown): TaskSummary {
  const summary = value as TaskSummary;
  if (
    !summary ||
    !timestamp(summary.since) ||
    !timestamp(summary.until) ||
    ![summary.total, summary.succeeded, summary.failed, summary.active].every(count) ||
    summary.succeeded + summary.failed > summary.total ||
    (summary.success_rate !== null &&
      (typeof summary.success_rate !== 'number' ||
        !Number.isFinite(summary.success_rate) ||
        summary.success_rate < 0 ||
        summary.success_rate > 100)) ||
    (summary.succeeded + summary.failed === 0) !== (summary.success_rate === null)
  )
    return invalid();
  return summary;
}
