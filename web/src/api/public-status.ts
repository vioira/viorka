import { ApiError, apiRequest } from './client';
import { isMetricTrends, type MetricTrends, mergeMetricTrends } from './metric-trends';
import type { DailyTrafficRecord } from './telemetry';

export type Category = { id: string; kind: 'group' | 'tag'; name: string; shared: boolean };
export type Catalog = { revision: number; items: Category[] };
export type PublishedNode = { id: string; alias: string };
export const dailyTrafficRanges = [7, 30, 90, 180, 366] as const;
export type DailyTrafficDays = 0 | (typeof dailyTrafficRanges)[number];
export type StatusVisibility = {
  show_billing: boolean;
  daily_traffic_days: DailyTrafficDays;
};
export type Publication = Partial<StatusVisibility> & {
  revision: number;
  enabled: boolean;
  nodes: PublishedNode[];
};
export type ProbePoint = { at: string; ping: number; loss: number };
export type ProbeLine = {
  slot: number;
  name: string;
  latest: ProbePoint | null;
  history: ProbePoint[];
};
export type Speed = { at: string; rx: number | null; tx: number | null };
export type StatusDiskIO = {
  read_bytes_per_second?: number;
  write_bytes_per_second?: number;
  read_iops?: number;
  write_iops?: number;
  await_ms?: number;
  util_percent?: number;
  quality: string[];
};
export type StatusDailyTraffic = DailyTrafficRecord;
export type StatusNode = PublishedNode & {
  cpu_cores?: number;
  clock_skew_seconds?: number | null;
  online: boolean;
  kind?: string;
  country: string;
  subdivision?: string;
  city?: string;
  os: string;
  arch?: string;
  group: string;
  tags: string[];
  ipv4: boolean;
  ipv6: boolean;
  ip_at: string | null;
  last_seen_at?: string;
  uptime: number | null;
  uptime_at: string | null;
  price: string | null;
  currency: string;
  months: number | null;
  expires: string | null;
  lifetime: { start: string; rx: string; tx: string; partial: boolean } | null;
  daily?: StatusDailyTraffic | null;
  fast: {
    sampled_at: string;
    received_at?: string;
    expires_at: string;
    cpu: number | null;
    ram_used: string | null;
    ram_total: string | null;
    swap_used?: string | null;
    swap_total?: string | null;
    rx: number | null;
    tx: number | null;
    tcp_inuse?: string | null;
    udp_inuse?: string | null;
    quota: string | null;
    period_rx: string | null;
    period_tx: string | null;
    period_start?: string | null;
    period_end: string | null;
    billing_mode: string;
    traffic_quality?: string[];
  } | null;
  full: {
    sampled_at: string;
    received_at?: string;
    expires_at: string;
    stale: boolean;
    load1: number | null;
    load5: number | null;
    load15: number | null;
    processes?: string | null;
    disk_used: string | null;
    disk_available: string | null;
    disk_total: string | null;
    disk_io?: StatusDiskIO | null;
  } | null;
  lines: ProbeLine[];
  speeds: Speed[];
  metric_trends?: MetricTrends;
};
export type StatusDirectoryNode = Pick<
  StatusNode,
  'id' | 'alias' | 'online' | 'kind' | 'group' | 'country' | 'subdivision' | 'city'
>;
export type StatusPage = Partial<StatusVisibility> & {
  extended_history?: boolean;
  title?: string;
  at: string;
  live: boolean;
  nodes: StatusNode[];
  rates: { day: string; quotes: Record<string, { date: string; rate: number }> | null };
};
type StatusNodePatch = Partial<StatusNode> & { speeds_drop?: number; speeds_append?: Speed[] };
export type StatusDelta = {
  at: string;
  nodes?: Record<string, StatusNodePatch>;
  rates?: StatusPage['rates'];
};

export function statusAccessLost(error: unknown): error is ApiError {
  return (
    error instanceof ApiError &&
    (error.status === 401 || error.status === 403 || error.status === 404)
  );
}

// Public status is JSON. A fresh baseline replaces all fields, including
// optional fields that disappeared, but identical readings can keep their identity.
function sameStatusValue(a: unknown, b: unknown): boolean {
  if (a === b) return true;
  if (!a || !b || typeof a !== 'object' || typeof b !== 'object') return false;
  if (Array.isArray(a) || Array.isArray(b)) {
    return (
      Array.isArray(a) &&
      Array.isArray(b) &&
      a.length === b.length &&
      a.every((value, i) => sameStatusValue(value, b[i]))
    );
  }
  const keys = Object.keys(a);
  return (
    keys.length === Object.keys(b).length &&
    keys.every(
      (key) =>
        Object.hasOwn(b, key) &&
        sameStatusValue((a as Record<string, unknown>)[key], (b as Record<string, unknown>)[key]),
    )
  );
}

function reuseStatusNode(previous: StatusNode, next: StatusNode): StatusNode {
  if (previous.speeds !== next.speeds && sameStatusValue(previous.speeds, next.speeds))
    next = { ...next, speeds: previous.speeds };
  if (previous.lifetime !== next.lifetime && sameStatusValue(previous.lifetime, next.lifetime))
    next = { ...next, lifetime: previous.lifetime };
  if (previous.lines !== next.lines) {
    const lines = next.lines.map((line, i) =>
      sameStatusValue(previous.lines[i], line) ? previous.lines[i] : line,
    );
    const unchanged =
      lines.length === previous.lines.length &&
      lines.every((line, i) => line === previous.lines[i]);
    next = { ...next, lines: unchanged ? previous.lines : lines };
  }
  return sameStatusValue(previous, next) ? previous : next;
}

export function reconcileStatusSnapshot(previous: StatusPage | null, next: StatusPage): StatusPage {
  if (!previous) return next;
  const byId = new Map(previous.nodes.map((node) => [node.id, node]));
  const nodes = next.nodes.map((node) => {
    const old = byId.get(node.id);
    return old ? reuseStatusNode(old, node) : node;
  });
  const unchanged =
    nodes.length === previous.nodes.length && nodes.every((node, i) => node === previous.nodes[i]);
  return { ...next, nodes: unchanged ? previous.nodes : nodes };
}

export function applyStatusDelta(page: StatusPage, delta: StatusDelta): StatusPage {
  return {
    ...page,
    at: delta.at,
    rates: delta.rates ?? page.rates,
    nodes: page.nodes.map((node) => {
      const patch = delta.nodes?.[node.id];
      if (!patch) return node;
      const { speeds_drop, speeds_append, metric_trends, ...fields } = patch;
      const updated = { ...node, ...fields };
      if (metric_trends)
        updated.metric_trends = mergeMetricTrends(node.metric_trends, metric_trends);
      if (speeds_append) updated.speeds = node.speeds.slice(speeds_drop ?? 0).concat(speeds_append);
      return reuseStatusNode(node, updated);
    }),
  };
}
export type StatusHistoryRange = '1h' | '6h' | '24h' | '2d' | '7d';
export const statusHistoryRanges: StatusHistoryRange[] = ['1h', '6h', '24h', '2d', '7d'];
export const statusObservationRange = (range: string | null) =>
  statusHistoryRanges.find((value) => value === range) ?? 'live';

export type StatusHistory = {
  start: string;
  end: string;
  probe_period: number;
  lines: ProbeLine[];
  charts: MetricTrends;
};
export const readCatalog = (signal?: AbortSignal) =>
  apiRequest<Catalog>('/node-categories', { signal });
export const saveCatalog = (c: Catalog, csrfToken: string) =>
  apiRequest('/node-categories', { method: 'PUT', json: c, csrfToken, responseType: 'void' });
export const assignCategories = (
  revision: number,
  nodes: string[],
  action: string,
  category: string,
  csrfToken: string,
) =>
  apiRequest('/node-categories/members', {
    method: 'PATCH',
    json: { revision, nodes, action, category },
    csrfToken,
    responseType: 'void',
  });
export const readPublication = (signal?: AbortSignal) =>
  apiRequest<Publication>('/settings/status-page', { signal });
export const publishStatus = (p: Publication, csrfToken: string) =>
  apiRequest('/settings/status-page', { method: 'PUT', json: p, csrfToken, responseType: 'void' });
export const previewStatus = (p: Publication, csrfToken: string) =>
  apiRequest<StatusPage>('/settings/status-page/preview', { method: 'POST', json: p, csrfToken });
export const readStatus = (signal?: AbortSignal, node?: string) =>
  apiRequest<StatusPage>('/status', { signal, query: { node } });
export const readStatusDirectory = (signal: AbortSignal) =>
  apiRequest<StatusDirectoryNode[]>('/status/nodes', { signal });
export const readHistory = async (id: string, range: StatusHistoryRange, signal: AbortSignal) => {
  const value = await apiRequest<StatusHistory>(`/status/nodes/${encodeURIComponent(id)}/history`, {
    query: { range },
    signal,
  });
  if (!value || !isMetricTrends(value.charts)) {
    throw new ApiError('历史指标格式无效，请刷新重试。', 'invalid-response');
  }
  return value;
};
