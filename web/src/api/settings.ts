import type { Session } from './auth';
import { ApiError, apiRequest } from './client';
import {
  DEFAULT_LOW_RESOURCE_PROBE_CONCURRENCY,
  DEFAULT_PROBE_CONCURRENCY,
  isProbeConcurrency,
} from './telemetry';

export interface PanelSettings {
  tcp_probe_concurrency?: number;
  tcp_probe_low_resource_concurrency?: number;
  tcp_probe_targets?: string[];
  tcp_probe_names?: string[];
  tcp_probe_display_targets?: string[] | null;
  revision: number;
  panel_name: string;
  public_origin: string;
  heartbeat_timeout_seconds: number;
  realtime_updates: boolean;
  subscription_portal_header?: boolean;
  offline_alert_minutes: number;
  auto_backup: boolean;
}
export interface SettingsResponse {
  settings: PanelSettings;
  active_origin: string;
  agent_user_agent_required?: boolean;
}
export interface Backup {
  id: string;
  created_at: string;
  size: number;
  status: 'running' | 'succeeded' | 'failed' | 'unreadable';
  phase?: 'exporting' | 'encrypting' | 'verifying' | 'uploading' | 'completed' | 'failed';
  remote_status?: 'uploading' | 'succeeded' | 'failed' | 'unknown';
  error_code?: string;
  error_detail?: string;
  cleanup_warning?: string;
  filename: string;
  trigger: 'manual' | 'scheduled' | '';
  expires_at: string | null;
}
export interface BackupList {
  items: Backup[];
  active_id: string;
  pending_restore: string;
  total: number;
  retention_days: number;
}
export const notificationEventKinds = [
  'trigger',
  'repeat',
  'recovery',
  'engine',
  'backup',
  'quota',
  'security',
  'rental',
] as const;

export interface Notification {
  node_name?: string;
  title?: string;
  event_kind?: (typeof notificationEventKinds)[number];
  read: boolean;
  id: string;
  node_id: string;
  created_at: string;
  message: string;
}
export const getSettings = (signal?: AbortSignal) =>
  apiRequest<SettingsResponse>('/settings', { signal });
export function probeConcurrency({
  tcp_probe_concurrency = DEFAULT_PROBE_CONCURRENCY,
  tcp_probe_low_resource_concurrency = DEFAULT_LOW_RESOURCE_PROBE_CONCURRENCY,
}: PanelSettings) {
  return { tcp_probe_concurrency, tcp_probe_low_resource_concurrency };
}
export async function saveSettings(session: Session, settings: PanelSettings) {
  const concurrency = probeConcurrency(settings);
  if (!Object.values(concurrency).every(isProbeConcurrency)) {
    throw new ApiError('探测并发数须为 1 至 30 的整数。', 'invalid-response');
  }
  return apiRequest<SettingsResponse>('/settings', {
    method: 'PUT',
    csrfToken: session.csrf_token,
    json: { ...settings, ...concurrency },
  });
}
export const changePassword = (session: Session, current_password: string, new_password: string) =>
  apiRequest('/auth/password', {
    method: 'POST',
    csrfToken: session.csrf_token,
    json: { current_password, new_password },
    responseType: 'void',
  });
export const logoutAll = (session: Session) =>
  apiRequest('/auth/logout-all', {
    method: 'POST',
    csrfToken: session.csrf_token,
    responseType: 'void',
  });
export const listBackups = (signal?: AbortSignal, pageIndex = 1, pageSize = 50) =>
  apiRequest<BackupList>('/backups', { signal, query: { pageIndex, pageSize } });
export const createBackup = (session: Session, key: string) =>
  apiRequest<Backup>('/backups', {
    method: 'POST',
    csrfToken: session.csrf_token,
    headers: { 'Idempotency-Key': key },
  });
export const restoreBackup = (session: Session, id: string, current_password: string) =>
  apiRequest<{ state: 'pending_restart'; id: string }>('/backups/restore', {
    method: 'POST',
    csrfToken: session.csrf_token,
    timeoutMs: 1860000,
    json: { id, current_password },
  });
export const cancelRestore = (session: Session) =>
  apiRequest('/backups/restore', {
    method: 'DELETE',
    csrfToken: session.csrf_token,
    responseType: 'void',
  });
export const listNotifications = (signal?: AbortSignal) =>
  apiRequest<{ items: Notification[] }>('/notifications', { signal });

export const setNotificationRead = (session: Session, id: string, read: boolean) =>
  apiRequest(`/notifications/${encodeURIComponent(id)}/read`, {
    method: 'PUT',
    csrfToken: session.csrf_token,
    json: { read },
    responseType: 'void',
  });

export const markNotificationsRead = (session: Session, ids: string[]) =>
  apiRequest('/notifications/read', {
    method: 'PUT',
    csrfToken: session.csrf_token,
    json: { ids },
    responseType: 'void',
  });

export interface BackupPolicy {
  revision: number;
  enabled: boolean;
  cron: string;
  retention_days: number;
  max_copies: number;
  exclude_history: boolean;
  s3: {
    enabled: boolean;
    endpoint: string;
    region: string;
    bucket: string;
    prefix: string;
    access_key: string;
    secret_key?: string;
    secret_configured: boolean;
    path_style: boolean;
  };
}
export const getBackupPolicy = (signal?: AbortSignal) =>
  apiRequest<BackupPolicy>('/backups/policy', { signal });
export const saveBackupPolicy = (session: Session, policy: BackupPolicy) =>
  apiRequest<BackupPolicy>('/backups/policy', {
    method: 'PUT',
    csrfToken: session.csrf_token,
    json: policy,
  });
export const deleteBackup = (session: Session, id: string) =>
  apiRequest(`/backups/${encodeURIComponent(id)}`, {
    method: 'DELETE',
    csrfToken: session.csrf_token,
    responseType: 'void',
    timeoutMs: 180000,
  });
export async function downloadBackup(id: string) {
  const path = `/backups/${encodeURIComponent(id)}/download`;
  // Only inspect metadata in the page. Let the browser stream the attachment
  // to disk and manage progress and any subsequent range requests.
  const headers = await apiRequest(path, { method: 'HEAD' });
  if (headers.get('Content-Type') !== 'application/octet-stream')
    throw new ApiError('备份文件不可用，请刷新记录后重试。', 'invalid-response');
  const link = document.createElement('a');
  link.href = `/api/v1${path}`;
  link.download = `${id}.backup`;
  link.click();
}

export interface TurnstileSettings {
  revision: number;
  enabled: boolean;
  login_enabled: boolean;
  site_key: string;
  secret_configured: boolean;
}
export const getTurnstileSettings = (signal?: AbortSignal) =>
  apiRequest<TurnstileSettings>('/settings/turnstile', { signal });
export const saveTurnstileSettings = (
  session: Session,
  { revision, enabled, login_enabled, site_key }: TurnstileSettings,
  secretKey: string,
) =>
  apiRequest<TurnstileSettings>('/settings/turnstile', {
    method: 'PUT',
    csrfToken: session.csrf_token,
    json: {
      revision,
      enabled,
      login_enabled,
      site_key: site_key.trim(),
      ...(secretKey.trim() && { secret_key: secretKey.trim() }),
    },
  });
