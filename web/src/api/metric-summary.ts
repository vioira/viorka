import {
  type DailyTraffic,
  decimalCounter,
  isDailyTraffic,
  isTCPProbeSummary,
  type TCPProbeSummary,
} from './telemetry';
export type MetricSummary = {
  ram_used?: string;
  ram_total?: string;
  load_1?: number;
  load_5?: number;
  load_15?: number;
  disk_used?: string;
  disk_available?: string;
  disk_total?: string;
  full_expires_at?: string;
  ipv4?: string;
  ipv6?: string;
  ip_expires_at?: string;
  quota_bytes?: string;
  period_rx_bytes?: string;
  period_tx_bytes?: string;
  daily_traffic?: DailyTraffic | null;
  tcp_probes?: TCPProbeSummary | null;
  traffic_billing_mode?: '' | 'both' | 'inbound' | 'outbound';
  traffic_expires_at?: string | null;
  received_at: string;
  expires_at: string;
  cpu: number | null;
  memory: number | null;
};
export type MetricSummaryFrame = {
  reset: boolean;
  items: Record<string, MetricSummary>;
  removed_ids: string[];
};
const date = (v: unknown) => typeof v === 'string' && Number.isFinite(Date.parse(v));
const percent = (v: unknown) =>
  v === null || (typeof v === 'number' && Number.isFinite(v) && v >= 0 && v <= 100);

export function isMetricSummary(value: unknown): value is MetricSummary {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return false;
  const s = value as Record<string, unknown>;
  return (
    date(s.received_at) &&
    date(s.expires_at) &&
    percent(s.cpu) &&
    percent(s.memory) &&
    (s.daily_traffic == null || isDailyTraffic(s.daily_traffic)) &&
    (s.tcp_probes == null || isTCPProbeSummary(s.tcp_probes)) &&
    (s.traffic_billing_mode === undefined ||
      s.traffic_billing_mode === '' ||
      s.traffic_billing_mode === 'both' ||
      s.traffic_billing_mode === 'inbound' ||
      s.traffic_billing_mode === 'outbound') &&
    (s.traffic_expires_at == null || date(s.traffic_expires_at)) &&
    ['full_expires_at', 'ip_expires_at'].every((key) => s[key] === undefined || date(s[key])) &&
    [
      'ram_used',
      'ram_total',
      'disk_used',
      'disk_total',
      'disk_available',
      'quota_bytes',
      'period_rx_bytes',
      'period_tx_bytes',
    ].every((key) => s[key] === undefined || decimalCounter(s[key])) &&
    ['load_1', 'load_5', 'load_15'].every((key) => {
      const load = s[key];
      return load === undefined || (typeof load === 'number' && Number.isFinite(load) && load >= 0);
    }) &&
    ['ipv4', 'ipv6'].every((key) => {
      const ip = s[key];
      return ip === undefined || (typeof ip === 'string' && ip.length > 0 && ip.length <= 45);
    })
  );
}

// Missing REST fields mean "no observation". An explicit empty summary
// from the active WS subscription invalidates the previous observation.
export function clearsMetricSummary(sample: MetricSummary) {
  return (
    sample.received_at === '0001-01-01T00:00:00Z' &&
    sample.expires_at === '0001-01-01T00:00:00Z' &&
    sample.cpu === null &&
    sample.memory === null &&
    !sample.daily_traffic &&
    !sample.tcp_probes &&
    !sample.traffic_billing_mode &&
    !sample.full_expires_at &&
    !sample.ip_expires_at &&
    !sample.traffic_expires_at &&
    sample.quota_bytes === undefined &&
    sample.period_rx_bytes === undefined &&
    sample.period_tx_bytes === undefined
  );
}

// An empty wire summary has a zero timestamp. Keep the last observed
// timestamp separately so delayed samples cannot undo that clear.
export function recordMetricClear(
  clearedThrough: Map<string, number>,
  id: string,
  previous: MetricSummary | undefined,
  next: MetricSummary,
) {
  if (!clearsMetricSummary(next)) {
    clearedThrough.delete(id);
  } else if (previous && !clearsMetricSummary(previous)) {
    clearedThrough.set(id, Date.parse(previous.received_at));
  }
}

export function acceptsMetricSummary(
  previous: MetricSummary | undefined,
  next: MetricSummary,
  clearedThrough?: number,
) {
  if (!previous || clearsMetricSummary(next)) return true;
  const received = Date.parse(next.received_at);
  return clearedThrough === undefined
    ? received >= Date.parse(previous.received_at)
    : received > clearedThrough;
}

export function parseMetricSummaryFrame(raw: unknown): MetricSummaryFrame {
  const frame = (typeof raw === 'string' ? JSON.parse(raw) : raw) as MetricSummaryFrame;
  if (
    !frame ||
    typeof frame.reset !== 'boolean' ||
    !frame.items ||
    typeof frame.items !== 'object' ||
    Array.isArray(frame.items) ||
    Object.keys(frame.items).length > 1024 ||
    !Array.isArray(frame.removed_ids) ||
    !frame.removed_ids.every((id) => typeof id === 'string') ||
    !Object.values(frame.items).every(isMetricSummary)
  )
    throw new Error('节点指标摘要格式无效');
  return frame;
}
export function mergeMetricSummaryFrame(
  current: Record<string, MetricSummary>,
  frame: MetricSummaryFrame,
) {
  const next = frame.reset ? ({} as Record<string, MetricSummary>) : { ...current };
  for (const [id, sample] of Object.entries(frame.items)) next[id] = sample;
  for (const id of frame.removed_ids) delete next[id];
  return next;
}
