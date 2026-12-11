import { sessionCountryCode, sessionRegion } from '@/utils/ip-region';
import { ApiError, apiRequest } from './client';
export type AuditRecord = {
  id: string;
  kind: 'user' | 'system';
  actor: string;
  action: string;
  target: string;
  ip: string;
  countryCode?: string;
  region?: string;
  time: string;
};
type AuditDTO = {
  id: string;
  kind: 'user' | 'system';
  actor_id: string;
  actor: string;
  action: string;
  action_label: string;
  resource_type: string;
  resource_id: string;
  target_user_id?: string;
  source_ip: string;
  source_location?: string;
  created_at: string;
};
export type AuditQueryFilters = {
  actor?: string;
  action?: string;
  resource_type?: string;
  q?: string;
  since?: string;
  until?: string;
};

export async function listAuditLogs(
  kind: string,
  pageIndex = 1,
  signal?: AbortSignal,
  pageSize = 50,
  filters: AuditQueryFilters = {},
) {
  const result = await apiRequest<{ items: AuditDTO[]; total: number }>('/audit-logs', {
    query: {
      kind,
      pageIndex,
      pageSize,
      ...(filters.actor ? { actor: filters.actor } : {}),
      ...(filters.action ? { action: filters.action } : {}),
      ...(filters.resource_type ? { resource_type: filters.resource_type } : {}),
      ...(filters.q ? { q: filters.q } : {}),
      ...(filters.since ? { since: filters.since } : {}),
      ...(filters.until ? { until: filters.until } : {}),
    },
    signal,
  });
  if (
    !result ||
    !Array.isArray(result.items) ||
    !Number.isSafeInteger(result.total) ||
    result.total < 0 ||
    !result.items.every(
      (v) =>
        v &&
        [
          'id',
          'actor_id',
          'actor',
          'action',
          'action_label',
          'resource_type',
          'resource_id',
          'source_ip',
          'created_at',
        ].every((key) => typeof v[key as keyof AuditDTO] === 'string') &&
        (v.source_location === undefined || typeof v.source_location === 'string') &&
        v.id &&
        v.action_label.trim() &&
        (v.kind === 'user' || v.kind === 'system') &&
        Number.isFinite(Date.parse(v.created_at)),
    )
  ) {
    throw new ApiError('审计日志响应格式无效，请联系管理员。', 'invalid-response');
  }
  return {
    total: result.total,
    items: result.items.map(
      (v): AuditRecord => ({
        id: v.id,
        kind: v.kind,
        actor: v.actor || v.actor_id || '系统',
        action: v.action_label,
        target: [
          v.resource_type,
          v.resource_id,
          v.target_user_id ? `目标用户 ${v.target_user_id}` : '',
        ]
          .filter(Boolean)
          .join(' / '),
        ip: v.source_ip || '未记录',
        countryCode: v.source_ip ? sessionCountryCode(v.source_location) : undefined,
        region: v.source_ip ? sessionRegion(v.source_location) : undefined,
        time: v.created_at,
      }),
    ),
  };
}
