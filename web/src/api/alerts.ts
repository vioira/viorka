import { apiRequest } from './client';

export const metricLabels = {
  cpu: 'CPU 使用率',
  memory: '内存使用率',
  disk: '文件系统使用率',
  upload: '上行速率',
  download: '下行速率',
  offline: '节点离线',
  probe_latency: 'TCP 探针延迟',
  probe_loss: 'TCP 探针丢包率',
  monthly: '月流量用量',
} as const;
export type Metric = keyof typeof metricLabels;
export interface AlertRule {
  id: string;
  name: string;
  metric: Metric;
  mode: 'average' | 'all' | 'duration' | 'gb' | 'percent';
  threshold: number;
  threshold_base?: 1024;
  window_minutes: number;
  repeat_minutes: number;
  enabled: boolean;
  recovery: boolean;
  nodes: string[];
  categories?: string[];
  exclude_nodes?: string[];
  exclude_categories?: string[];
  channels: string[];
  template: string;
}
export const channelLabels = {
  telegram: 'Telegram',
  bark: 'Bark',
  webhook: '通用 Webhook',
  smtp: 'SMTP 邮件',
  feishu: '飞书',
  dingtalk: '钉钉',
  wecom: '企业微信',
  discord: 'Discord',
  slack: 'Slack',
} as const;
export interface AlertChannel {
  id: string;
  name: string;
  kind: keyof typeof channelLabels;
  system_events?: boolean;
  smtp_server?: string;
  smtp_user?: string;
  smtp_from?: string;
  proxy?: string;
  topic_id?: number;
  target: string;
}
export interface AlertMessage {
  title: string;
  body: string;
}
export type EventMessages = Record<'trigger' | 'repeat' | 'recovery', AlertMessage>;
export interface AlertTemplate extends EventMessages {
  id: string;
  name: string;
}
export interface AlertSilence {
  id: string;
  name: string;
  starts_at: string;
  ends_at: string;
  recurrence: 'once' | 'daily' | 'weekly';
  rule_id?: string;
}
export interface AlertConfig {
  silences?: AlertSilence[];
  revision: number;
  timezone: string;
  rules: AlertRule[];
  templates: AlertTemplate[];
  channels: AlertChannel[];
}
export interface AlertDeliveryQueue {
  pending: number;
  oldest_at?: string;
  next_retry_at?: string;
}
export interface AlertSettings {
  config: AlertConfig;
  credentials: Record<string, boolean>;
  delivery: Record<string, { state: string; at: string; detail: string }>;
  queues: Record<string, AlertDeliveryQueue>;
}
const path = '/settings/notifications';
export const getAlertSettings = (signal?: AbortSignal) =>
  apiRequest<AlertSettings>(path, { signal });
export const saveAlertSettings = (
  csrfToken: string,
  config: AlertConfig,
  secrets?: Record<string, string>,
  expectedCancellations?: Record<string, number>,
) =>
  apiRequest<AlertSettings>(path, {
    method: 'PUT',
    csrfToken,
    json: { config, secrets, expected_cancellations: expectedCancellations },
  });
export const testAlertChannel = (csrfToken: string, id: string) =>
  apiRequest(`${path}/channels/${id}/test`, { method: 'POST', csrfToken, responseType: 'void' });
export const previewAlertTemplate = (
  csrfToken: string,
  template: AlertTemplate,
  timezone: string,
  signal?: AbortSignal,
) =>
  apiRequest<EventMessages>(`${path}/preview`, {
    method: 'POST',
    csrfToken,
    signal,
    json: { template, timezone },
  });

export type AlertNodeStatus = {
  id: string;
  name: string;
  state: string;
  active: boolean;
};
export const getAlertRuleStatus = (
  id: string,
  pageIndex: number,
  signal: AbortSignal,
  pageSize = 50,
) =>
  apiRequest<{ items: AlertNodeStatus[]; total: number }>(`${path}/rules/${id}/status`, {
    query: { pageIndex, pageSize },
    signal,
  });

export type SamplingCheck =
  | {
      rule: Pick<
        AlertRule,
        | 'metric'
        | 'window_minutes'
        | 'nodes'
        | 'categories'
        | 'exclude_nodes'
        | 'exclude_categories'
      >;
    }
  | {
      node: {
        id: string;
        collection_seconds: number;
        http_report_seconds: number;
        wss_report_seconds: number;
      };
    };

export type SamplingRisk = {
  node_id: string;
  node_name: string;
  rule_id?: string;
  rule_name?: string;
  metric: Metric;
  interval_seconds: number;
  snapshot_gap_seconds?: number;
  window_minutes: number;
  suggested_minutes: number;
};

export function checkAlertSampling(
  csrfToken: string,
  draft: SamplingCheck,
  pageIndex: number,
  pageSize: number,
  signal: AbortSignal,
) {
  return apiRequest<{ items: SamplingRisk[]; total: number }>(`${path}/sampling`, {
    method: 'POST',
    csrfToken,
    signal,
    json: draft,
    query: { pageIndex, pageSize },
  });
}
