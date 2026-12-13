import { ApiError, apiRequest } from './client';
import { probeTargetKey, uniqueProbeKeys } from './tcp-probe-target';
import {
  isTCPProbeBatch,
  MAX_TCP_PROBE_TARGETS,
  type TCPProbe,
  type TCPProbeBatch,
} from './telemetry';

export const tcpRanges = {
  '1h': { label: '1 小时', seconds: 3600, period: 60 },
  '6h': { label: '6 小时', seconds: 21600, period: 300 },
  '24h': { label: '24 小时', seconds: 86400, period: 900 },
  '2d': { label: '2 天', seconds: 172800, period: 900 },
  '7d': { label: '7 天', seconds: 604800, period: 3600 },
} as const;
export type TCPRange = keyof typeof tcpRanges;
export type ProbeExtrema = { min_ping?: number; max_ping?: number; max_loss: number };
type HistoricalProbeBatch = TCPProbeBatch & { extrema?: Record<string, ProbeExtrema> };
export type TCPHistoryPoint = HistoricalProbeBatch & { bucket_start: number };

// Chart rows repeatedly read the same immutable batches. Index each batch
// once and let the index expire together with its samples.
type BatchIndex = { probes: Map<string, TCPProbe>; extrema: Map<string, ProbeExtrema> };
const indexes = new WeakMap<HistoricalProbeBatch, BatchIndex>();

function indexBatch(batch: HistoricalProbeBatch) {
  const prior = indexes.get(batch);
  if (prior) return prior;
  const probes = new Map<string, TCPProbe>();
  const extrema = new Map<string, ProbeExtrema>();
  for (const probe of batch.targets) {
    const key = probeTargetKey(probe.target);
    if (key) probes.set(key, probe);
  }
  for (const [target, value] of Object.entries(batch.extrema ?? {})) {
    const key = probeTargetKey(target);
    if (key) extrema.set(key, value);
  }
  const index = { probes, extrema };
  indexes.set(batch, index);
  return index;
}

function validExtrema(value: ProbeExtrema) {
  return (
    value &&
    Number.isInteger(value.max_loss) &&
    value.max_loss >= 0 &&
    value.max_loss <= 100 &&
    ((value.min_ping === undefined && value.max_ping === undefined) ||
      (typeof value.min_ping === 'number' &&
        Number.isFinite(value.min_ping) &&
        value.min_ping >= 0 &&
        typeof value.max_ping === 'number' &&
        Number.isFinite(value.max_ping) &&
        value.max_ping >= value.min_ping))
  );
}

function mergeExtrema(previous: ProbeExtrema | undefined, next: ProbeExtrema) {
  if (!previous) return next;
  return {
    min_ping:
      previous.min_ping === undefined
        ? next.min_ping
        : Math.min(previous.min_ping, next.min_ping ?? previous.min_ping),
    max_ping:
      previous.max_ping === undefined
        ? next.max_ping
        : Math.max(previous.max_ping, next.max_ping ?? previous.max_ping),
    max_loss: Math.max(previous.max_loss, next.max_loss),
  };
}
export type TCPHistory = {
  start: string;
  end: string;
  period_seconds: number;
  points: TCPHistoryPoint[];
};

export function parseTCPHistory(v: unknown): TCPHistory | undefined {
  if (!v || typeof v !== 'object') return;
  const h = v as TCPHistory;
  const start = Date.parse(h.start),
    end = Date.parse(h.end);
  if (
    !Number.isFinite(start) ||
    !Number.isFinite(end) ||
    end <= start ||
    end - start > 604800000 ||
    ![60, 300, 900, 3600].includes(h.period_seconds) ||
    !Array.isArray(h.points) ||
    h.points.length > 240
  )
    return;
  const period = h.period_seconds;
  if (Math.floor((end - 1) / (period * 1000)) - Math.floor(start / (period * 1000)) + 1 > 240)
    return;
  const seen = new Set<string>();
  for (const p of h.points) {
    if (
      !isTCPProbeBatch(p) ||
      (p.extrema !== undefined &&
        (!p.extrema ||
          typeof p.extrema !== 'object' ||
          Array.isArray(p.extrema) ||
          !uniqueProbeKeys(Object.keys(p.extrema), MAX_TCP_PROBE_TARGETS) ||
          Object.values(p.extrema).some((v) => !validExtrema(v)))) ||
      !Number.isSafeInteger(p.bucket_start) ||
      p.bucket_start % period !== 0
    )
      return;
    const at = Date.parse(p.sampled_at);
    const key = `${p.bucket_start}`;
    if (
      at < start ||
      at >= end ||
      Math.floor(at / (period * 1000)) * period !== p.bucket_start ||
      seen.has(key)
    )
      return;
    seen.add(key);
  }
  return h;
}

export async function getTCPHistory(id: string, range: TCPRange, signal?: AbortSignal) {
  const raw = await apiRequest<unknown>(`/nodes/${encodeURIComponent(id)}/tcp-probes/history`, {
    query: { range },
    signal,
  });
  const data = parseTCPHistory(raw);
  if (!data) throw new ApiError('探测历史数据格式无效，请刷新重试。', 'invalid-response');
  return data;
}

export function mergeTCPHistory(
  previous: TCPHistory | undefined,
  raw: unknown,
  node: string,
  range: TCPRange,
): TCPHistory {
  const data = parseTCPHistory(raw);
  const frame = raw as { node_id?: unknown; range?: unknown; reset?: unknown; targets?: unknown };
  const targets = uniqueProbeKeys(frame?.targets, 720);
  const included = (probe: TCPProbe) => targets?.has(probeTargetKey(probe.target) ?? '');
  if (
    !data ||
    frame.node_id !== node ||
    frame.range !== range ||
    typeof frame.reset !== 'boolean' ||
    data.period_seconds !== tcpRanges[range].period ||
    !targets ||
    data.points.some((point) => !point.targets.every(included)) ||
    (!frame.reset && (!previous || previous.period_seconds !== data.period_seconds))
  ) {
    throw new ApiError('探测历史增量格式无效，请刷新历史。', 'invalid-response');
  }
  const points = new Map<string, TCPHistoryPoint>();
  const start = Date.parse(data.start),
    end = Date.parse(data.end);
  for (const point of [...(frame.reset ? [] : (previous?.points ?? [])), ...data.points]) {
    const at = Date.parse(point.sampled_at);
    if (at < start || at >= end || !point.targets.some(included)) continue;
    const key = `${point.bucket_start}`;
    const old = points.get(key);
    if (!old || Date.parse(old.sampled_at) < at) points.set(key, point);
  }
  return {
    ...data,
    points: [...points.values()].sort((a, b) => a.bucket_start - b.bucket_start),
  };
}

// Use the latest actual sample in each display bucket. Never carry a sample into a gap.
export function tcpHistorySlots(
  points: HistoricalProbeBatch[],
  target: string,
  start: number,
  end: number,
  period: number,
) {
  const buckets = new Map<number, TCPProbe & { sampled_at: string }>();
  const key = probeTargetKey(target) ?? '';
  const extrema = new Map<number, ProbeExtrema>();
  for (const point of [...points].sort(
    (a, b) => Date.parse(a.sampled_at) - Date.parse(b.sampled_at),
  )) {
    const at = Date.parse(point.sampled_at);
    if (at < start || at >= end) continue;
    const bucket = Math.floor(at / (period * 1000)) * period;
    const index = indexBatch(point);
    const range = index.extrema.get(key);
    if (range) extrema.set(bucket, mergeExtrema(extrema.get(bucket), range));
    const old = buckets.get(bucket);
    if (!old || Date.parse(old.sampled_at) < at) {
      const probe = index.probes.get(key);
      if (probe) buckets.set(bucket, { ...probe, sampled_at: point.sampled_at });
      else buckets.delete(bucket);
    }
  }
  const slots: {
    start: number;
    point?: TCPProbe & { sampled_at: string };
    extrema?: ProbeExtrema;
  }[] = [];
  for (let at = Math.floor(start / (period * 1000)) * period; at * 1000 < end; at += period) {
    slots.push({ start: at, point: buckets.get(at), extrema: extrema.get(at) });
  }
  return slots;
}

export function latestTCPProbe(points: TCPProbeBatch[], target: string) {
  let latest: TCPProbe | undefined;
  const key = probeTargetKey(target);
  if (!key) return;
  let latestAt = -Infinity;
  for (const batch of points) {
    const at = Date.parse(batch.sampled_at);
    if (at <= latestAt) continue;
    const probe = indexBatch(batch).probes.get(key);
    if (probe) {
      latest = probe;
      latestAt = at;
    }
  }
  return latest;
}

// Summarize stored window snapshots; these are not individual connection attempts.
export function tcpHistorySummary(
  history: TCPHistory | undefined,
  target: string,
): TCPProbe | undefined {
  const key = probeTargetKey(target);
  if (!key) return;
  const probes: TCPProbe[] = [];
  for (const point of history?.points ?? []) {
    const probe = indexBatch(point).probes.get(key);
    if (probe) probes.push(probe);
  }
  if (!probes.length) return;
  const pings = probes
    .map((probe) => probe.ping)
    .filter((ping) => ping >= 0)
    .sort((a, b) => a - b);
  const middle = Math.floor(pings.length / 2);
  const ping = !pings.length
    ? -1
    : pings.length % 2
      ? pings[middle]
      : (pings[middle - 1] + pings[middle]) / 2;
  return {
    target,
    ping,
    loss: probes.reduce((sum, probe) => sum + probe.loss, 0) / probes.length,
  };
}

// Summarize available snapshots within each completed, fixed UTC interval.
export function tcpHistoryBlocks(
  history: TCPHistory | undefined,
  target: string,
  range: TCPRange,
  now: number,
) {
  if (!history) return [];
  const key = probeTargetKey(target) ?? '';
  const { seconds, period } = tcpRanges[range];
  const width = Math.ceil(seconds / period / 20) * period;
  const end = Math.floor(Math.min(now, Date.parse(history.end)) / (width * 1000)) * width;
  const start =
    Math.ceil(Math.max(end - seconds, Date.parse(history.start) / 1000) / width) * width;
  const blocks: { start: number; end: number; point?: TCPProbe; extrema?: ProbeExtrema }[] = [];
  for (let at = start; at < end; at += width) {
    const points = history.points.filter((batch) => {
      const sampled = Date.parse(batch.sampled_at) / 1000;
      return sampled >= at && sampled < at + width;
    });
    blocks.push({
      start: at,
      end: at + width,
      point: tcpHistorySummary({ ...history, points }, target),
      extrema: points.reduce<ProbeExtrema | undefined>((acc, point) => {
        const value = indexBatch(point).extrema.get(key);
        return value ? mergeExtrema(acc, value) : acc;
      }, undefined),
    });
  }
  return blocks;
}
