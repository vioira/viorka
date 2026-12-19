import type { Session } from './auth';
import { apiRequest } from './client';
import type { TaskRecord } from './tasks';

export const subscriptionFormats = [
  { value: 'mihomo', label: 'Mihomo' },
  { value: 'sing-box', label: 'sing-box' },
  { value: 'loon', label: 'Loon' },
  { value: 'shadowrocket', label: 'Shadowrocket' },
  { value: 'quantumult-x', label: 'Quantumult X' },
  { value: 'surge', label: 'Surge' },
  { value: 'stash', label: 'Stash' },
  { value: 'generic', label: '通用' },
] as const;

export type SubscriptionFormat = (typeof subscriptionFormats)[number]['value'];
export interface SubscriptionCondition {
  kind: 'contains' | 'regex';
  pattern: string;
}
export interface SubscriptionRule {
  id: string;
  name: string;
  format: SubscriptionFormat;
  template_id: string;
  conditions: SubscriptionCondition[];
  position: number;
  version: number;
  references: number;
  enabled: boolean;
}
export interface SubscriptionRuleEdit {
  name: string;
  template_id: string;
  conditions: SubscriptionCondition[];
  position: number;
  version: number;
  expected_references: number;
  enabled: boolean;
  confirm: boolean;
}
export interface ServiceRef {
  node_id: string;
  engine_id: string;
  service_id: string;
}
export interface ServiceConnectivity {
  runtime_status?: string;
  node_offline?: boolean;
  external_connectivity?: 'unverified' | 'pending' | 'passed' | 'stale' | 'failed' | 'unavailable';
  verified_at?: string;
  probe_detail?: string;
}
export interface SubscriptionService extends ServiceRef, ServiceConnectivity {
  shared_users?: boolean;
  grant_version?: number;
  meter_sampled_at?: string;
  entry_type?: 'direct' | 'relay';
  landing_name?: string;
  selectable?: boolean;
  node_name: string;
  engine: string;
  protocol: string;
  service_name: string;
  status: 'available' | 'pending' | 'invalid' | 'unavailable' | 'forbidden';
  reason: string;
  public_host: string;
  public_port: number;
  incompatible_formats: SubscriptionFormat[];
  sing_box_min_version?: string;
}
export interface SubscriptionFetchSummary {
  at: string;
  format: string;
  result: string;
}
export interface RecoveryService {
  id: string;
  name: string;
  listen_port: number;
  public_host: string;
  public_port: number;
  change: 'added' | 'changed' | 'removed' | 'unchanged';
  credentials_changed: boolean;
  confirmed: boolean;
  enabled: boolean;
}
export interface RecoveryOrphanUser {
  grant_id: string;
  service_id: string;
  version: number;
  revoking: boolean;
}
export interface RecoveryStatus {
  orphan_count?: number;
  orphan_scan_state?: 'scanning' | 'ready';
  orphan_users?: RecoveryOrphanUser[];
  changes: RecoveryChange[];
  engine_id: string;
  engine_name: string;
  node_id: string;
  node_name: string;
  node_public_host: string;
  node_state: string;
  runtime_status: string;
  state: 'pending' | 'matched' | 'mismatch';
  task_id: string;
  task_state: string;
  error_code: string;
  observed_revision: number;
  draft_needs_review: boolean;
  services: RecoveryService[];
}

export interface RecoveryChange {
  resource: string;
  field: string;
  before: string;
  after: string;
}

export const listSubscriptionRules = (signal?: AbortSignal) =>
  apiRequest<{ items: SubscriptionRule[] }>('/subscription-rules', { signal });
export const saveSubscriptionRule = (
  rule: SubscriptionRule | null,
  edit: SubscriptionRuleEdit,
  session: Session,
) =>
  apiRequest<SubscriptionRule>(rule ? `/subscription-rules/${rule.id}` : '/subscription-rules', {
    method: rule ? 'PUT' : 'POST',
    csrfToken: session.csrf_token,
    json: edit,
  });
export const swapSubscriptionRules = (
  earlier: SubscriptionRule,
  later: SubscriptionRule,
  confirm: boolean,
  session: Session,
) => {
  const entry = (rule: SubscriptionRule) => ({
    id: rule.id,
    version: rule.version,
    expected_references: rule.references,
  });
  return apiRequest('/subscription-rules/swap', {
    method: 'POST',
    csrfToken: session.csrf_token,
    json: { earlier: entry(earlier), later: entry(later), confirm },
    responseType: 'void',
  });
};
export const deleteSubscriptionRule = (rule: SubscriptionRule, session: Session) =>
  apiRequest(`/subscription-rules/${rule.id}`, {
    method: 'DELETE',
    csrfToken: session.csrf_token,
    json: { version: rule.version },
    responseType: 'void',
  });
export const testSubscriptionRules = (userAgent: string, session: Session) =>
  apiRequest<{ matched: boolean; rule_id: string; format: string }>('/subscription-rules/test', {
    method: 'POST',
    csrfToken: session.csrf_token,
    json: { user_agent: userAgent, rule_ids: [] },
  });
export const listSubscriptionRecoveries = (pageIndex = 1, signal?: AbortSignal, pageSize = 20) =>
  apiRequest<{ items: RecoveryStatus[]; total: number }>('/subscription-recovery', {
    query: { pageIndex, pageSize },
    signal,
  });
export const getSubscriptionRecovery = (id: string, signal?: AbortSignal) =>
  apiRequest<RecoveryStatus>(`/subscription-recovery/${id}`, { signal });
export const checkSubscriptionRecovery = (engine: RecoveryStatus, key: string, session: Session) =>
  apiRequest<TaskRecord>(`/subscription-recovery/${engine.engine_id}/check`, {
    method: 'POST',
    csrfToken: session.csrf_token,
    json: { idempotency_key: key },
  });
export const revokeRecoveryOrphan = (
  engineId: string,
  grant: RecoveryOrphanUser,
  session: Session,
) =>
  apiRequest(`/subscription-recovery/${engineId}/revoke-orphan`, {
    method: 'POST',
    csrfToken: session.csrf_token,
    json: { grant_id: grant.grant_id, version: grant.version, confirm: true },
    responseType: 'void',
  });
export const adoptSubscriptionRecovery = (engine: RecoveryStatus, session: Session) =>
  apiRequest(`/subscription-recovery/${engine.engine_id}/adopt`, {
    method: 'POST',
    csrfToken: session.csrf_token,
    json: { task_id: engine.task_id, confirm: true },
    responseType: 'void',
  });
export const confirmSubscriptionEndpoint = (
  engine: RecoveryStatus,
  service: RecoveryService,
  host: string,
  port: number,
  session: Session,
) =>
  apiRequest(`/subscription-recovery/${engine.engine_id}/endpoint`, {
    method: 'POST',
    csrfToken: session.csrf_token,
    json: {
      service_id: service.id,
      expected_host: service.public_host,
      expected_port: service.public_port,
      public_host: host,
      public_port: port,
      confirm: true,
    },
    responseType: 'void',
  });

export interface SubscriptionReplacement {
  pattern: string;
  replacement: string;
  parameter: string;
  value: string;
}
export interface SubscriptionTemplate {
  id: string;
  name: string;
  format: SubscriptionFormat;
  body: string;
  replacements: SubscriptionReplacement[];
  script: string;
  node_name?: string;
  version: number;
  references: number;
  builtin: boolean;
}
export interface SubscriptionTemplateEdit {
  name: string;
  format: SubscriptionFormat;
  body: string;
  replacements: SubscriptionReplacement[];
  script: string;
  node_name?: string;
  version: number;
  expected_references: number;
  confirm: boolean;
}
export const listSubscriptionTemplates = (signal?: AbortSignal) =>
  apiRequest<{ items: SubscriptionTemplate[] }>('/subscription-templates', { signal });
export const saveSubscriptionTemplate = (
  id: string | null,
  edit: SubscriptionTemplateEdit,
  session: Session,
) =>
  apiRequest<SubscriptionTemplate>(
    id ? `/subscription-templates/${id}` : '/subscription-templates',
    {
      method: id ? 'PUT' : 'POST',
      csrfToken: session.csrf_token,
      json: edit,
    },
  );
export const deleteSubscriptionTemplate = (item: SubscriptionTemplate, session: Session) =>
  apiRequest(`/subscription-templates/${item.id}`, {
    method: 'DELETE',
    csrfToken: session.csrf_token,
    json: { version: item.version },
    responseType: 'void',
  });
export const previewSubscriptionTemplate = (
  template: SubscriptionTemplateEdit,
  userAgent: string,
  params: Record<string, string>,
  session: Session,
) =>
  apiRequest<{ body: string; content_type: string }>('/subscription-templates/preview', {
    method: 'POST',
    csrfToken: session.csrf_token,
    json: { template, request: { user_agent: userAgent, params } },
  });
