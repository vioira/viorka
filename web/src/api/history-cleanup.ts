import { ApiError, apiRequest } from './client';

export type CleanupScope = 'tasks' | 'audit-logs';
export const cleanupKinds = {
  tasks: [
    { value: 'node.inspect', label: '节点检查' },
    { value: 'traffic.calibrate', label: '流量校准' },
    { value: 'agent.update', label: 'Agent 更新历史' },
  ],
  'audit-logs': [
    { value: 'system', label: '系统事件' },
    { value: 'user', label: '用户操作' },
  ],
};
export const cleanupStates = [
  { value: 'succeeded', label: '成功' },
  { value: 'failed', label: '失败' },
  { value: 'cancelled', label: '已取消' },
  { value: 'rolled_back', label: '已回滚' },
];

export type CleanupPolicy = {
  revision: number;
  enabled: boolean;
  retention_days: number;
  keep_count: number;
  frequency: 'hourly' | 'daily';
  hour_utc: number;
  kinds: string[];
  states?: string[];
};
export type CleanupStatus = {
  policy: CleanupPolicy;
  next_run?: string;
  last_run?: string;
  last_result: 'never' | 'succeeded' | 'failed';
  last_deleted: number;
};
export type CleanupPreview = { cutoff: string; expired: number; eligible: number };

const integer = (value: unknown, min: number, max = Number.MAX_SAFE_INTEGER): value is number =>
  typeof value === 'number' && Number.isSafeInteger(value) && value >= min && value <= max;
const time = (value: unknown) => typeof value === 'string' && Number.isFinite(Date.parse(value));
function selection(values: unknown, options: { value: string }[]) {
  return (
    Array.isArray(values) &&
    values.length > 0 &&
    new Set(values).size === values.length &&
    values.every((v) => options.some((option) => option.value === v))
  );
}
export function validCleanupPolicy(scope: CleanupScope, p: CleanupPolicy) {
  return (
    !!p &&
    integer(p.revision, 1) &&
    typeof p.enabled === 'boolean' &&
    integer(p.retention_days, 1, 36500) &&
    integer(p.keep_count, 0, 2147483647) &&
    (p.frequency === 'daily' || p.frequency === 'hourly') &&
    integer(p.hour_utc, 0, 23) &&
    selection(p.kinds, cleanupKinds[scope]) &&
    (scope === 'tasks' ? selection(p.states, cleanupStates) : p.states === undefined)
  );
}
function status(scope: CleanupScope, v: CleanupStatus) {
  if (
    !v ||
    !validCleanupPolicy(scope, v.policy) ||
    !integer(v.last_deleted, 0) ||
    (v.policy.enabled ? !time(v.next_run) : v.next_run !== undefined) ||
    !['never', 'succeeded', 'failed'].includes(v.last_result) ||
    (v.last_result === 'never' ? v.last_run !== undefined : !time(v.last_run))
  )
    throw new ApiError('清理策略响应无效，请重新读取。', 'invalid-response');
  return v;
}
export async function getCleanup(scope: CleanupScope, signal: AbortSignal) {
  return status(scope, await apiRequest<CleanupStatus>(`/settings/cleanup/${scope}`, { signal }));
}
export async function saveCleanup(
  scope: CleanupScope,
  p: CleanupPolicy,
  csrfToken: string,
  signal: AbortSignal,
) {
  return status(
    scope,
    await apiRequest<CleanupStatus>(`/settings/cleanup/${scope}`, {
      method: 'PUT',
      json: p,
      csrfToken,
      signal,
    }),
  );
}
export async function previewCleanup(
  scope: CleanupScope,
  p: CleanupPolicy,
  csrfToken: string,
  signal: AbortSignal,
) {
  const v = await apiRequest<CleanupPreview>(`/settings/cleanup/${scope}/preview`, {
    method: 'POST',
    json: p,
    csrfToken,
    signal,
  });
  if (!v || !time(v.cutoff) || !integer(v.expired, 0) || !integer(v.eligible, 0, v.expired))
    throw new ApiError('清理预览响应无效，请重新预览。', 'invalid-response');
  return v;
}
