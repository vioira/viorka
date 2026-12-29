import type { TaskRelayProbe } from './task-diagnostics';
import type { TaskSummary } from './tasks';

export type OverviewAttentionCategory = 'node' | 'service' | 'lifecycle' | 'member';

export type OverviewAttention = {
  node_id: string;
  title: string;
  detail: string;
  tone: 'danger' | 'warning' | string;
  category?: OverviewAttentionCategory | string;
  route?: string;
  occurred_at?: string;
};

export type OverviewThroughput = {
  rx_bytes_per_second?: number;
  tx_bytes_per_second?: number;
  reporting_nodes: number;
  online_nodes: number;
};

export type OverviewProtocolCount = {
  protocol: string;
  count: number;
};

export type OverviewRelaySummary = {
  total: number;
  passed: number;
  failed: number;
  pending: number;
  stopped: number;
  note?: string;
};

export type OverviewCertificateSummary = {
  total: number;
  expiring_soon: number;
  expired: number;
  nearest_name?: string;
  nearest_days?: number;
  scan_error_count: number;
};

export type OverviewAgentSummary = {
  total: number;
  up_to_date: number;
  updatable: number;
  latest_version?: string;
};

export type OverviewBillingSummary = {
  tracked_nodes: number;
  expiring_7d: number;
  expired: number;
};

export type OverviewClientFormatCount = {
  format: string;
  count: number;
};

export type OverviewMemberQuotaItem = {
  id: string;
  username: string;
  used_bytes: number;
  limit_bytes: number;
  status: 'active' | 'exhausted' | 'expired' | string;
  kind: 'subscription' | 'relay' | string;
};

export type OverviewMemberSummary = {
  total: number;
  healthy: number;
  quota: number;
  attention: number;
  inactive: number;
  total_used_bytes: number;
  fetches_24h: number;
  fetches_24h_partial?: boolean;
  clients: OverviewClientFormatCount[];
  top_members: OverviewMemberQuotaItem[];
};

export type OverviewTaskItem = {
  relay_probe?: TaskRelayProbe;
  id: string;
  node_id: string;
  node_name: string;
  operation: string;
  operation_name: string;
  state: string;
  updated_at: string;
};

export type OverviewAuditItem = {
  id: string;
  actor: string;
  action: string;
  action_label: string;
  resource_type: string;
  resource_id: string;
  created_at: string;
};

export type Overview = {
  nodes: number;
  online: number;
  offline: number;
  pending: number;
  disabled: number;
  services: number;
  synced: number;
  pending_services: number;
  failed_services: number;
  tasks: TaskSummary;
  attention: OverviewAttention[];
  throughput?: OverviewThroughput;
  protocols?: OverviewProtocolCount[];
  relays?: OverviewRelaySummary;
  certificates?: OverviewCertificateSummary;
  agents?: OverviewAgentSummary;
  billing?: OverviewBillingSummary;
  members?: OverviewMemberSummary;
  recent_tasks?: OverviewTaskItem[];
  recent_audit?: OverviewAuditItem[];
};

export type TrafficRange = 'day' | 'week' | 'month';

export type OverviewTrafficNode = {
  node_id: string;
  name: string;
  country_code?: string;
  state: string;
  rx_bytes: string;
  tx_bytes: string;
  quota_used_bytes?: string;
  quota_limit_bytes?: string;
  quota_quality?: string[];
  quota_estimated?: boolean;
};

export type OverviewTraffic = {
  start: string;
  end: string;
  timezone: string;
  expected_nodes: number;
  rx_bytes: string | null;
  tx_bytes: string | null;
  partial: boolean;
  points: {
    date: string;
    rx_bytes: string | null;
    tx_bytes: string | null;
    reporting_nodes: number;
    partial: boolean;
    sampled_at: string;
  }[];
  top_nodes?: OverviewTrafficNode[];
};
