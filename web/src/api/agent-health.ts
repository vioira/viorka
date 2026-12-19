const counters = [
  'pending_samples',
  'pending_bytes',
  'oldest_pending_seconds',
  'inflight_samples',
  'dropped_limit',
  'dropped_expired',
  'dropped_oversized',
  'dropped_unsupported',
  'retry_batches',
  'retry_samples',
  'acknowledged_samples',
  'limited_rounds',
  'buffer_bytes',
  'buffer_samples',
  'buffer_limit_bytes',
  'buffer_limit_samples',
  'estimated_report_bytes',
  'report_budget_bytes',
  'refusals',
  'base_wait_seconds',
] as const;
const timestamps = [
  'fast_at',
  'full_at',
  'ip_at',
  'probe_at',
  'traffic_save_at',
  'send_at',
  'accepted_at',
] as const;
const failures = [
  'fast_error',
  'full_error',
  'ip_error',
  'probe_error',
  'traffic_save_error',
] as const;

export const diagnosticModes = {
  ordinary: '常规上报',
  realtime: '实时上报',
  degraded: '上报降级',
  blocked: '上报已阻断',
  unsupported: '协议不兼容',
};

export const diagnosticErrors = {
  overloaded: '面板负载过高',
  rate_limited: '上报受到限流',
  network_error: '传输失败',
  invalid_batch: '样本批次无效',
  invalid_response: '上报回执无效',
  stale_session: '上报会话已更换',
  session_expired: '上报会话已过期',
  session_invalid: '上报会话无效',
  identity_revoked: '身份已吊销',
  node_disabled: '节点已禁用',
  tls_error: 'TLS 验证失败',
  unsupported_protocol: '协议不兼容',
  stale_demand: '实时订阅已变更',
  lease_expired: '实时订阅已过期',
};

export type TelemetryDiagnostics = Record<(typeof counters)[number], number> &
  Record<(typeof failures)[number], boolean> &
  Partial<Record<(typeof timestamps)[number], number>> & {
    mode: keyof typeof diagnosticModes;
    send_error?: keyof typeof diagnosticErrors;
  };

export const serviceMeterLabels = {
  ready: '可读取服务流量',
  waiting: '等待首次计量',
  permission_denied: '无权读取计数器，请检查 nftables 权限和容器的 NET_ADMIN 能力',
  unsupported: '内核不支持服务计量，请检查 nf_tables 和计数器支持',
  table_error: '服务计量表异常，请检查 nftables 计数表和 Agent 日志',
} as const;

export type AgentHealthSnapshot = {
  connected_at?: string;
  heartbeat_at?: string;
  diagnostics_enabled: boolean;
  capabilities?: string[];
  service_meter?: keyof typeof serviceMeterLabels;
  diagnostics?: TelemetryDiagnostics;
};

export function isAgentHealth(value: unknown): value is AgentHealthSnapshot {
  if (!value || typeof value !== 'object') return false;
  const h = value as AgentHealthSnapshot;
  if (
    typeof h.diagnostics_enabled !== 'boolean' ||
    [h.connected_at, h.heartbeat_at].some(
      (at) => at !== undefined && (typeof at !== 'string' || !Number.isFinite(Date.parse(at))),
    ) ||
    (h.capabilities !== undefined &&
      (!Array.isArray(h.capabilities) ||
        h.capabilities.length > 48 ||
        h.capabilities.some((v) => typeof v !== 'string'))) ||
    (h.service_meter !== undefined &&
      (typeof h.service_meter !== 'string' ||
        !Object.hasOwn(serviceMeterLabels, h.service_meter) ||
        !h.capabilities?.includes('engine.service.meter.v1'))) ||
    (!h.connected_at && (h.heartbeat_at || h.diagnostics_enabled || h.capabilities))
  )
    return false;
  const d = h.diagnostics;
  return (
    d === undefined ||
    Boolean(
      h.diagnostics_enabled &&
        h.heartbeat_at &&
        d &&
        typeof d.mode === 'string' &&
        Object.hasOwn(diagnosticModes, d.mode) &&
        (d.send_error === undefined ||
          (typeof d.send_error === 'string' && Object.hasOwn(diagnosticErrors, d.send_error))) &&
        counters.every((key) => Number.isSafeInteger(d[key]) && d[key] >= 0) &&
        failures.every((key) => typeof d[key] === 'boolean') &&
        timestamps.every((key) => {
          const at = d[key];
          return at === undefined || (Number.isSafeInteger(at) && at > 0 && at <= 253402300799);
        }),
    )
  );
}
