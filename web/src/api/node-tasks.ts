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

export type NodeTask = {
  relay_probe?: TaskRelayProbe;
  node_name?: string;
  id: string;
  created_at: string;
  node_id: string;
  operation: string;
  operation_name: string;
  state: string;
  error_code: string;
  blocked_reason?: string;
  diagnostic?: EngineDiagnostic;
  update_diagnostic?: UpdateDiagnostic;
  result?: unknown;
  attempt: number;
  deadline_at: string;
};
export const taskStates: Record<string, string> = {
  queued: '排队中',
  dispatched: '已派发',
  accepted: '已接收',
  running: '执行中',
  succeeded: '已完成',
  failed: '失败',
  canceled: '已取消',
  cancelled: '已取消',
  rolled_back: '已回滚',
};
export function parseTask(value: unknown, nodeId: string): NodeTask {
  const task = value as NodeTask | null;
  if (
    !task ||
    task.node_id !== nodeId ||
    !task.id ||
    !task.operation_name ||
    !validTaskProbe(task.operation, task.relay_probe) ||
    !['id', 'node_id', 'operation', 'operation_name', 'state', 'error_code', 'deadline_at'].every(
      (key) => typeof (task as unknown as Record<string, unknown>)[key] === 'string',
    ) ||
    !Number.isInteger(task.attempt) ||
    task.attempt < 0 ||
    !Number.isFinite(Date.parse(task.deadline_at))
  )
    throw new ApiError('任务数据格式无效，请刷新重试。', 'invalid-response');
  return {
    ...task,
    update_diagnostic: updateDiagnosticFromResult(task.result),
    diagnostic: parseEngineDiagnostic(task.result),
  };
}
export async function getNodeTask(node: string, id: string, signal?: AbortSignal) {
  return parseTask(await apiRequest(`/tasks/${encodeURIComponent(id)}`, { signal }), node);
}
export async function listNodeTasks(
  id: string,
  pageIndex = 1,
  signal?: AbortSignal,
  pageSize = 50,
) {
  const data = await apiRequest<{ items?: unknown; total: number }>(`/nodes/${id}/tasks`, {
    query: { pageIndex, pageSize },
    signal,
  });
  if (!data || !Array.isArray(data.items))
    throw new ApiError('任务列表格式无效，请刷新重试。', 'invalid-response');
  return { items: data.items.map((task) => parseTask(task, id)), total: data.total };
}
export async function inspectNode(id: string, session: Session, key: string) {
  return parseTask(
    await apiRequest(`/nodes/${id}/tasks`, {
      method: 'POST',
      csrfToken: session.csrf_token,
      json: { operation: 'node.inspect', idempotency_key: key },
    }),
    id,
  );
}
export async function revokeNode(id: string, session: Session) {
  await apiRequest(`/nodes/${id}/revoke`, {
    method: 'POST',
    csrfToken: session.csrf_token,
    responseType: 'void',
  });
}
