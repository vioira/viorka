import { ApiError, apiRequest } from './client';
import {
  type EngineDiagnostic,
  parseEngineDiagnostic,
  type UpdateDiagnostic,
  updateDiagnosticFromResult,
} from './task-diagnostics';

export const taskOperations = [
  { value: 'engine.apply', label: '应用引擎配置' },
  { value: 'engine.install', label: '安装引擎' },
  { value: 'engine.upgrade', label: '升级引擎' },
  { value: 'engine.start', label: '启动引擎' },
  { value: 'engine.stop', label: '停止引擎' },
  { value: 'engine.uninstall', label: '卸载引擎' },
  { value: 'engine.inspect', label: '检查引擎' },
  { value: 'engine.recover', label: '核对恢复引擎' },
  { value: 'engine.singbox.users', label: '同步共享授权' },
  { value: 'node.inspect', label: '检查节点' },
  { value: 'agent.update', label: '更新 Agent' },
  { value: 'traffic.calibrate', label: '校准节点流量' },
] as const;

export const taskFilters = [
  { value: 'all', label: '全部' },
  { value: 'queued', label: '排队中' },
  { value: 'succeeded', label: '成功' },
  { value: 'failed', label: '失败' },
];
export type TaskRecord = {
  agent_update?: {
    source: 'auto' | 'manual';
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
export type TaskPage = { items: TaskRecord[]; next_cursor: string };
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
    !task.idempotency_key ||
    !count(task.attempt) ||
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
  after = '',
  signal?: AbortSignal,
  filters: TaskQueryFilters = {},
): Promise<TaskPage> {
  const result = await apiRequest<TaskPage>('/tasks', {
    query: {
      state,
      after,
      limit: 50,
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
  if (!result || !Array.isArray(result.items) || typeof result.next_cursor !== 'string')
    return invalid();
  const items = result.items.map(parseTask);
  if (
    new Set(items.map((task) => task.id)).size !== items.length ||
    (result.next_cursor && result.next_cursor !== items.at(-1)?.id)
  )
    return invalid();
  return { items, next_cursor: result.next_cursor };
}
export async function getTask(id: string, signal?: AbortSignal): Promise<TaskRecord> {
  const task = parseTask(await apiRequest(`/tasks/${id}`, { signal }));
  if (task.id !== id) return invalid();
  return task;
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
