import type { Session } from './auth';
import { apiRequest } from './client';

export type CertificateSource = 'manual' | 'directory';

export type CertificateDeploymentState =
  | 'pending'
  | 'syncing'
  | 'active'
  | 'stopped_ready'
  | 'failed'
  | 'unknown'
  | 'restore_pending';

export interface CertificateDeploymentProgress {
  total_nodes: number;
  active_nodes: number;
  pending_nodes: number;
  failed_nodes: number;
  unknown_nodes: number;
  total_services: number;
  active_services: number;
}

export interface CertificateSummary {
  id: string;
  name: string;
  source: CertificateSource;
  source_dir_key: string;
  domains: string[];
  issuer: string;
  not_before: string;
  not_after: string;
  days_remaining: number;
  expiring_soon: boolean;
  latest_version: number;
  target_version: number;
  latest_fingerprint: string;
  latest_revoked?: boolean;
  granted_node_count: number;
  referenced_service_count: number;
  deployment_summary: CertificateDeploymentProgress;
  last_scan_error: string;
  last_scanned_at: string;
  updated_at: string;
}

export interface CertificateVersionMeta {
  version: number;
  leaf_sha256: string;
  subject_cn: string;
  domains: string[];
  issuer: string;
  serial_number: string;
  not_before: string;
  not_after: string;
  revoked: boolean;
  revoked_at: string;
  source_note: string;
  created_by: string;
  created_at: string;
}

export interface CertificateGrantedNode {
  node_id: string;
  node_name: string;
  node_state: string;
  certificate_capable: boolean;
  referenced_services: number;
  granted_at: string;
}

export interface CertificateServiceDeployment {
  node_id: string;
  node_name: string;
  node_state: string;
  certificate_capable: boolean;
  engine_id: string;
  engine_name: 'sing-box' | 'xray' | string;
  engine_status: string;
  engine_run_intent: 'running' | 'stopped' | string;
  has_unpublished_draft: boolean;
  service_id: string;
  service_name: string;
  protocol: 'hysteria2' | 'tuic' | string;
  listen_port: number;
  server_name: string;
  current_version: number;
  pending_version: number;
  observed_fingerprint: string;
  state: CertificateDeploymentState;
  error_code: string;
  error_message: string;
  active_task_id: string;
  updated_at: string;
}

export interface CertificateDetail {
  node_deployment_available?: boolean;
  certificate: CertificateSummary;
  versions: CertificateVersionMeta[];
  granted_nodes: CertificateGrantedNode[];
  deployments: CertificateServiceDeployment[];
}

export interface CreateCertificateRequest {
  name: string;
  fullchain_pem: string;
  privkey_pem: string;
  node_ids?: string[];
}

export interface PreviewCertificateVersionRequest {
  base_version: number;
  fullchain_pem: string;
  privkey_pem: string;
}

export type CertificateExpectedAction =
  | 'apply_running_engine'
  | 'stage_stopped_engine'
  | 'queue_offline_node';

export interface CertificateVersionImpactItem {
  node_id: string;
  node_name: string;
  node_state: string;
  engine_id: string;
  engine_name: string;
  engine_run_intent: string;
  has_unpublished_draft: boolean;
  service_id: string;
  service_name: string;
  protocol: string;
  server_name: string;
  expected_action: CertificateExpectedAction;
}

export interface CertificateVersionPreview {
  node_deployment_available?: boolean;
  base_version: number;
  next_version: number;
  unchanged: boolean;
  confirmation: string;
  parsed: {
    leaf_sha256: string;
    subject_cn: string;
    domains: string[];
    issuer: string;
    not_before: string;
    not_after: string;
  };
  impact: {
    node_count: number;
    service_count: number;
    online_running_engines: number;
    stopped_engines: number;
    offline_nodes: number;
    items: CertificateVersionImpactItem[];
  };
}

export interface UploadCertificateVersionRequest {
  base_version: number;
  confirmation: string;
  fullchain_pem: string;
  privkey_pem: string;
  deploy: boolean;
}

export interface DeployCertificateRequest {
  version?: number;
  node_ids?: string[];
}

export interface DeployCertificateResponse {
  certificate_id: string;
  target_version: number;
  dispatched_nodes: number;
  pending_nodes: number;
  pending_offline_nodes: number;
  skipped_unchanged_nodes: number;
}

export interface ReconcileCertificateNodeResponse {
  task_id: string;
  operation: 'certificate.inspect' | 'certificate.sync' | string;
}

export interface CertificateScanItem {
  source_dir_key: string;
  certificate_id: string;
  outcome: 'created' | 'updated' | 'unchanged' | 'failed';
  version: number;
  leaf_sha256: string;
  error_code: string;
  error_message: string;
}

export interface CertificateScanRun {
  id: string;
  trigger: 'scheduled' | 'manual' | 'catchup' | 'restore_recovery' | string;
  status: 'succeeded' | 'partial_failed' | 'failed' | string;
  total_dirs: number;
  updated_count: number;
  unchanged_count: number;
  failed_count: number;
  started_at: string;
  finished_at: string;
  triggered_by: string;
  items: CertificateScanItem[];
}

export interface CertificateAlert {
  id: string;
  kind: 'certificate_import_failed' | 'certificate_deploy_failed' | 'certificate_expiring';
  state: 'trigger' | 'recovery';
  title: string;
  message: string;
  updated_at: string;
}

export interface CertificateScannerStatus {
  trigger_configured?: boolean;
  configured: boolean;
  directory: string;
  enabled: boolean;
  daily_time: string;
  timezone: string;
  revision: number;
  last_scan_at: string;
  next_scan_at: string;
  recent_runs: CertificateScanRun[];
  recent_alerts: CertificateAlert[];
}

export interface UpdateCertificateScannerRequest {
  revision: number;
  enabled: boolean;
  daily_time: string;
  timezone: string;
}

export interface ListCertificatesParams {
  pageSize?: number;
  pageIndex?: number;
  source?: CertificateSource | '';
  status?: 'issue' | 'expiring' | 'unreferenced' | 'available' | 'preset' | '';
  query?: string;
  node_id?: string;
  sni?: string;
}

export const listCertificates = (params: ListCertificatesParams = {}, signal?: AbortSignal) =>
  apiRequest<{ items: CertificateSummary[]; total: number }>('/certificates', {
    query: {
      pageSize: params.pageSize ?? 50,
      pageIndex: params.pageIndex ?? 1,
      ...(params.source ? { source: params.source } : {}),
      ...(params.status ? { status: params.status } : {}),
      ...(params.query ? { query: params.query } : {}),
      ...(params.node_id ? { node_id: params.node_id } : {}),
      ...(params.sni ? { sni: params.sni } : {}),
    },
    signal,
  });

export const getCertificate = (id: string, signal?: AbortSignal) =>
  apiRequest<CertificateDetail>(`/certificates/${encodeURIComponent(id)}`, { signal });

export const createCertificate = (payload: CreateCertificateRequest, session: Session) =>
  apiRequest<CertificateDetail>('/certificates', {
    method: 'POST',
    json: payload,
    csrfToken: session.csrf_token,
    timeoutMs: 20000,
  });

export const previewCertificateVersion = (
  id: string,
  payload: PreviewCertificateVersionRequest,
  session: Session,
) =>
  apiRequest<CertificateVersionPreview>(
    `/certificates/${encodeURIComponent(id)}/versions/preview`,
    {
      method: 'POST',
      json: payload,
      csrfToken: session.csrf_token,
      timeoutMs: 20000,
    },
  );

export const uploadCertificateVersion = (
  id: string,
  payload: UploadCertificateVersionRequest,
  session: Session,
) =>
  apiRequest<CertificateDetail>(`/certificates/${encodeURIComponent(id)}/versions`, {
    method: 'POST',
    json: payload,
    csrfToken: session.csrf_token,
    timeoutMs: 20000,
  });

export const revokeCertificateVersion = (id: string, version: number, session: Session) =>
  apiRequest<CertificateDetail>(`/certificates/${encodeURIComponent(id)}/versions/revoke`, {
    method: 'POST',
    json: { version },
    csrfToken: session.csrf_token,
  });

export const deployCertificate = (
  id: string,
  payload: DeployCertificateRequest,
  session: Session,
) =>
  apiRequest<DeployCertificateResponse>(`/certificates/${encodeURIComponent(id)}/deploy`, {
    method: 'POST',
    json: payload,
    csrfToken: session.csrf_token,
  });

export const setCertificateGrants = (id: string, nodeIds: string[], session: Session) =>
  apiRequest<CertificateDetail>(`/certificates/${encodeURIComponent(id)}/grants`, {
    method: 'PUT',
    json: { node_ids: nodeIds },
    csrfToken: session.csrf_token,
  });

export const reconcileCertificateNode = (
  id: string,
  nodeId: string,
  session: Session,
  forceRetry = false,
) =>
  apiRequest<ReconcileCertificateNodeResponse>(
    `/certificates/${encodeURIComponent(id)}/nodes/${encodeURIComponent(nodeId)}/reconcile`,
    {
      method: 'POST',
      json: { force_retry: forceRetry },
      csrfToken: session.csrf_token,
    },
  );

export const deleteCertificate = (id: string, session: Session) =>
  apiRequest(`/certificates/${encodeURIComponent(id)}`, {
    method: 'DELETE',
    csrfToken: session.csrf_token,
    responseType: 'void',
  });

export const getCertificateScanner = (signal?: AbortSignal) =>
  apiRequest<CertificateScannerStatus>('/certificates/scanner', { signal });

export const updateCertificateScanner = (
  payload: UpdateCertificateScannerRequest,
  session: Session,
) =>
  apiRequest<CertificateScannerStatus>('/certificates/scanner', {
    method: 'PUT',
    json: payload,
    csrfToken: session.csrf_token,
  });

export const runCertificateScan = (session: Session) =>
  apiRequest<CertificateScanRun>('/certificates/scanner/run', {
    method: 'POST',
    csrfToken: session.csrf_token,
    timeoutMs: 30000,
  });

export function certificateSourceLabel(source: CertificateSource): string {
  return source === 'directory' ? '目录导入' : '手动上传';
}

export function deploymentStateMeta(state: CertificateDeploymentState): {
  label: string;
  tone: 'neutral' | 'success' | 'info' | 'warning' | 'danger';
} {
  switch (state) {
    case 'active':
      return { label: '已生效', tone: 'success' };
    case 'stopped_ready':
      return { label: '已落盘（引擎停止）', tone: 'neutral' };
    case 'pending':
      return { label: '待部署', tone: 'warning' };
    case 'syncing':
      return { label: '同步中', tone: 'info' };
    case 'failed':
      return { label: '部署失败', tone: 'danger' };
    case 'unknown':
      return { label: '结果未知', tone: 'warning' };
    case 'restore_pending':
      return { label: '恢复待核对', tone: 'warning' };
    default:
      return { label: state, tone: 'neutral' };
  }
}

export function scanTriggerLabel(trigger: string): string {
  return (
    (
      {
        scheduled: '每日定时',
        manual: '手动扫描',
        catchup: '停机补跑',
        restore_recovery: '恢复补扫',
      } as Record<string, string>
    )[trigger] ?? trigger
  );
}

export function scanOutcomeMeta(outcome: CertificateScanItem['outcome']): {
  label: string;
  tone: 'neutral' | 'success' | 'info' | 'danger';
} {
  switch (outcome) {
    case 'created':
      return { label: '首次导入', tone: 'success' };
    case 'updated':
      return { label: '发现新版', tone: 'info' };
    case 'unchanged':
      return { label: '无变化', tone: 'neutral' };
    case 'failed':
      return { label: '校验失败', tone: 'danger' };
  }
}

export function expectedActionLabel(action: CertificateExpectedAction): string {
  switch (action) {
    case 'apply_running_engine':
      return '合并应用并执行本地 QUIC 握手校验（短暂中断活跃连接）';
    case 'stage_stopped_engine':
      return '仅落盘新证书与配置，引擎保持停止状态';
    case 'queue_offline_node':
      return '节点离线，记为待部署，重连后自动同步';
  }
}

export function certificateDeployFeedback(result: DeployCertificateResponse): string {
  const counts: string[] = [];
  if (result.dispatched_nodes > 0) counts.push(`${result.dispatched_nodes} 台已排入任务队列`);
  if (result.pending_nodes > 0) counts.push(`${result.pending_nodes} 台在线待处理`);
  if (result.pending_offline_nodes > 0) counts.push(`${result.pending_offline_nodes} 台离线待部署`);
  if (result.skipped_unchanged_nodes > 0)
    counts.push(`${result.skipped_unchanged_nodes} 台无需重复部署`);
  return counts.length ? `${counts.join('，')}。` : '当前没有服务引用此证书。';
}

export function summarizeDeploymentProgress(progress: CertificateDeploymentProgress): {
  label: string;
  tone: 'neutral' | 'success' | 'warning' | 'danger';
  ratio: number;
  hasIssue: boolean;
} {
  if (progress.total_nodes === 0) {
    return { label: '未引用', tone: 'neutral', ratio: 0, hasIssue: false };
  }
  const ratio = Math.round((progress.active_nodes / progress.total_nodes) * 100);
  const issues: string[] = [];
  if (progress.failed_nodes > 0) issues.push(`${progress.failed_nodes} 失败`);
  if (progress.pending_nodes > 0) issues.push(`${progress.pending_nodes} 待部署`);
  if (progress.unknown_nodes > 0) issues.push(`${progress.unknown_nodes} 待核对`);

  if (progress.failed_nodes > 0) {
    return {
      label: `${progress.active_nodes}/${progress.total_nodes} 已生效（${issues.join('，')}）`,
      tone: 'danger',
      ratio,
      hasIssue: true,
    };
  }
  if (progress.pending_nodes > 0 || progress.unknown_nodes > 0) {
    return {
      label: `${progress.active_nodes}/${progress.total_nodes} 已生效（${issues.join('，')}）`,
      tone: 'warning',
      ratio,
      hasIssue: true,
    };
  }
  return {
    label: `${progress.active_nodes}/${progress.total_nodes} 已生效`,
    tone: 'success',
    ratio: 100,
    hasIssue: false,
  };
}

export function certificateExpiry({
  days_remaining,
  expiring_soon,
  latest_revoked,
}: Pick<CertificateSummary, 'days_remaining' | 'expiring_soon' | 'latest_revoked'>): {
  label: string;
  tone: 'danger' | 'warning' | 'neutral';
} {
  if (latest_revoked) return { label: '已吊销', tone: 'danger' };
  if (days_remaining < 0) return { label: '已过期', tone: 'danger' };
  return {
    label: days_remaining === 0 ? '不足 1 天' : `剩余 ${days_remaining} 天`,
    tone: expiring_soon ? 'warning' : 'neutral',
  };
}

export function shortFingerprint(fingerprint: string): string {
  if (!fingerprint) return '';
  return fingerprint.length > 16 ? `${fingerprint.slice(0, 12)}...` : fingerprint;
}

export function formatShortDate(iso: string): string {
  if (!iso) return '未记录';
  const parsed = Date.parse(iso);
  if (!Number.isFinite(parsed)) return iso;
  return new Date(parsed).toLocaleString('zh-CN', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  });
}

export function formatCalendarDate(iso: string): string {
  if (!iso) return '未知';
  const parsed = Date.parse(iso);
  if (!Number.isFinite(parsed)) return iso;
  return new Date(parsed).toLocaleDateString('zh-CN', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
  });
}
