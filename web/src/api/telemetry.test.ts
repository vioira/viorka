import { describe, expect, it } from 'vitest';
import { telemetryCharts } from '@/views/nodes/components/telemetry-chart';
import { isMonitoringSnapshot, isStale } from './monitoring';
import { type LiveSnapshot, mergeMetricFrame, parseMetricFrame } from './realtime';
import {
  currentTraffic,
  decimalPercent,
  filesystemUsagePercent,
  isTelemetryControl,
  isTelemetrySnapshot,
  type TelemetrySnapshot,
  telemetryReceivedAt,
  telemetryStale,
  trafficPeriodEnd,
} from './telemetry';

const at = '2026-01-01T00:00:00Z';
const time = Date.parse(at);
it('only uses counters inside the reported half-open period and accepts legacy snapshots', () => {
  const sample = telemetry();
  const fast = sample.fast;
  if (!fast?.traffic) throw new Error('missing test traffic');
  const traffic = fast.traffic;
  for (const end of [undefined, '0001-01-01T00:00:00Z']) {
    traffic.period_end = end;
    expect(isTelemetrySnapshot(sample)).toBe(true);
    expect(trafficPeriodEnd(traffic)).toBeUndefined();
    expect(currentTraffic(fast, time)).toBe(traffic);
  }
  traffic.period_end = '2026-01-29T16:00:00Z';
  const end = Date.parse(traffic.period_end);
  expect(currentTraffic(fast, time - 1)).toBeUndefined();
  expect(currentTraffic(fast, time)).toBe(traffic);
  expect(currentTraffic(fast, end - 1)).toBe(traffic);
  expect(currentTraffic(fast, end)).toBeUndefined();
  expect(currentTraffic({ ...fast, errors: ['traffic_unavailable'] }, time)).toBeUndefined();
  traffic.period_end = 'invalid';
  expect(isTelemetrySnapshot(sample)).toBe(false);
});

it('keeps receipt time separate from sample time and validates signed clock offsets', () => {
  const sample = telemetry();
  const received = '2026-01-01T00:00:11Z';
  sample.fast_received_at = received;
  expect(telemetryReceivedAt(sample, 'fast')).toBe(received);
  expect(telemetryReceivedAt({ ...sample, fast: undefined }, 'fast')).toBeUndefined();
  sample.full_received_at = '0001-01-01T00:00:00Z';
  expect(telemetryReceivedAt(sample, 'full')).toBeUndefined();
  const control = { mode: 'realtime', references: 1, lease_remaining_seconds: 60 };
  expect(isTelemetryControl({ ...control, clock_skew_seconds: -9 })).toBe(true);
  expect(isTelemetryControl({ ...control, clock_skew_seconds: '9' })).toBe(false);
  expect(isTelemetryControl({ ...control, clock_skew_seconds: 1.5 })).toBe(false);
});
it('keeps an absent probe report distinct from a confirmed zero and validates round counts', () => {
  const control = { mode: 'http', references: 0, lease_remaining_seconds: 0 };
  expect(isTelemetryControl(control)).toBe(true);
  for (const source of ['global', 'local', 'node']) {
    expect(isTelemetryControl({ ...control, probe_status: { source, count: 0 } })).toBe(true);
  }
  for (const probe_status of [
    { source: 'other', count: 1 },
    { source: 'local', count: 31 },
  ]) {
    expect(isTelemetryControl({ ...control, probe_status })).toBe(false);
  }
  const last = { sampled_at: at, count: 1, failed: 1, expired: true };
  expect(isTelemetrySnapshot({ ...telemetry(), last_probe: last })).toBe(true);
  for (const patch of [{ count: 0 }, { failed: 2 }, { sampled_at: '' }, { expired: 1 }]) {
    expect(isTelemetrySnapshot({ ...telemetry(), last_probe: { ...last, ...patch } })).toBe(false);
  }
});
function telemetry(): TelemetrySnapshot {
  return {
    run_id: '00000000-0000-4000-8000-000000000001',
    sequence: 1,
    reset: true,
    settings: {
      revision: 1,
      collection_seconds: 60,
      http_report_seconds: 30,
      wss_report_seconds: 2,
      connection_mode: 'auto_http_wss',
    },
    metrics_received_at: at,
    fast_received_at: at,
    full_received_at: at,
    public_ip_received_at: at,
    fast_stale: false,
    full_stale: false,
    public_ip_stale: false,
    fast: {
      sequence: '9007199254740993',
      sampled_at: at,
      elapsed_seconds: 60,
      cpu_percent: 0,
      ram_total: '9007199254740993',
      ram_used: '4503599627370496',
      filter_revision: 'a'.repeat(64),
      interfaces: [],
      errors: [],
      traffic: {
        month_start: at,
        rx_bytes: '9007199254740993',
        tx_bytes: '0',
        filter_revision: 'a'.repeat(64),
        quality: ['partial'],
      },
    },
    full: {
      sequence: '1',
      sampled_at: at,
      elapsed_seconds: 30,
      errors: [],
    },
    public_ip: { sequence: '1', sampled_at: at, ipv4: '203.0.113.1', errors: [] },
    points: [
      {
        sequence: 1,
        sample_sequence: '9007199254740993',
        at,
        received_at: at,
        values: { cpu_percent: 0, memory_percent: 50 },
      },
    ],
  };
}
function snapshot(t = telemetry()): LiveSnapshot {
  return {
    management_online: false,
    telemetry: t,
    telemetry_control: { mode: 'http', references: 0, lease_remaining_seconds: 0 },
    received_at: t.metrics_received_at,
    stale: false,
    history: [],
    sequence: t.sequence,
    reset: t.reset,
    points: [],
  };
}
const frame = (s: LiveSnapshot) => ({ reset: false, items: { n: s }, removed_ids: [] });
describe('telemetry REST and WebSocket contract', () => {
  it('updates the clock warning on a control-only frame without advancing samples', () => {
    const sample = snapshot();
    if (!sample.telemetry_control) throw new Error('missing control');
    const offset = {
      ...sample,
      telemetry_control: { ...sample.telemetry_control, clock_skew_seconds: -10 },
    };
    const old = mergeMetricFrame({}, parseMetricFrame(JSON.stringify(frame(offset))));
    expect(old.n.telemetry_control?.clock_skew_seconds).toBe(-10);
    const next = snapshot();
    next.reset = false;
    if (!next.telemetry) throw new Error('missing telemetry');
    next.telemetry.reset = false;
    delete next.telemetry.fast;
    delete next.telemetry.full;
    next.telemetry.points = [];
    const cleared = mergeMetricFrame(old, parseMetricFrame(JSON.stringify(frame(next))));
    expect(cleared.n.telemetry_control?.clock_skew_seconds).toBeUndefined();
    expect(cleared.n.telemetry?.fast?.sampled_at).toBe(at);
    expect(cleared.n.telemetry?.fast_received_at).toBe(at);
  });

  it('accepts exact decimal counters, C greater than R, and empty negotiation snapshots', () => {
    expect(isMonitoringSnapshot(snapshot())).toBe(true);
    expect(
      parseMetricFrame(JSON.stringify(frame(snapshot()))).items.n.telemetry?.fast?.sequence,
    ).toBe('9007199254740993');
    const t = telemetry();
    delete t.fast;
    delete t.full;
    delete t.public_ip;
    t.run_id = '';
    t.points = [];
    t.sequence = 0;
    expect(isTelemetrySnapshot(t)).toBe(true);
  });
  it('ages each group from its own sample and receipt, independent of management', () => {
    const s = snapshot();
    expect(isStale(s, time + 179999)).toBe(false);
    expect(isStale(s, time + 180000)).toBe(true);
    const t = telemetry();
    t.metrics_received_at = new Date(time + 180000).toISOString();
    expect(telemetryStale(t, 'fast', time + 180000)).toBe(true);
    expect(telemetryStale(t, 'full', time + 90000)).toBe(true);
    expect(telemetryStale(t, 'public_ip', time + 1799999)).toBe(false);
    expect(telemetryStale(t, 'public_ip', time + 1800000)).toBe(true);
    expect(
      telemetryStale(t, 'fast', time + 90000, {
        mode: 'realtime',
        references: 1,
        lease_remaining_seconds: 90,
      }),
    ).toBe(true);
  });
  it('keeps raw payloads out of chart retention and updates mode and groups', () => {
    const initial = mergeMetricFrame({}, frame(snapshot()));
    const next = telemetry();
    next.reset = false;
    next.sequence = 2;
    next.points = [{ ...next.points[0], sequence: 2, sample_sequence: '9007199254740994' }];
    const combined = mergeMetricFrame(initial, frame(snapshot(next)));
    expect(combined.n.telemetry?.points.map((p) => p.sequence)).toEqual([2]);
    expect(mergeMetricFrame(combined, frame(snapshot(next)))).toEqual(combined);
    const control = snapshot({ ...next, points: [] });
    control.telemetry_control = {
      reporting_paused: true,
      pending_revision: 12,
      mode: 'pending',
      references: 1,
      lease_remaining_seconds: 90,
    };
    expect(mergeMetricFrame(combined, frame(control)).n.telemetry?.points).toHaveLength(0);
    expect(mergeMetricFrame(combined, frame(control)).n.telemetry_control?.mode).toBe('pending');
    expect(mergeMetricFrame(combined, frame(control)).n.telemetry_control).toMatchObject({
      reporting_paused: true,
      pending_revision: 12,
    });
    const restarted = telemetry();
    restarted.run_id = '00000000-0000-4000-8000-000000000002';
    expect(mergeMetricFrame(combined, frame(snapshot(restarted))).n.telemetry?.points).toHaveLength(
      1,
    );
  });
  it('parses raw snapshots without maintaining a client history window', () => {
    const t = telemetry();
    t.sequence = 600;
    t.metrics_received_at = new Date(time + 600000).toISOString();
    t.points = Array.from({ length: 600 }, (_, i) => ({
      sequence: i + 1,
      sample_sequence: String(i + 1),
      at: new Date(time + (i + 1) * 1000).toISOString(),
      received_at: t.metrics_received_at,
      values: { cpu_percent: i % 100 },
    }));
    const parsed = parseMetricFrame(JSON.stringify(frame(snapshot(t))));
    expect(parsed.items.n.telemetry?.points).toHaveLength(600);
    const merged = mergeMetricFrame({}, parsed);
    expect(merged.n.telemetry?.points).toEqual(t.points);
    const later = {
      ...t,
      reset: false,
      points: [],
      metrics_received_at: new Date(time + 1140000).toISOString(),
    };
    expect(mergeMetricFrame(merged, frame(snapshot(later))).n.telemetry?.points).toEqual([]);
  });
  it('rejects malformed groups, rounded counters, cursor mismatch and invalid settings', () => {
    for (const patch of [
      { points: null },
      { sequence: -1 },
      { fast: { ...telemetry().fast, ram_total: 9007199254740992 } },
      { settings: { ...telemetry().settings, collection_seconds: 61 } },
      { full: { ...telemetry().full, disk_io: Array(65).fill({}) } },
    ]) {
      expect(isTelemetrySnapshot({ ...telemetry(), ...patch })).toBe(false);
    }
    const bad = snapshot();
    bad.sequence = 2;
    expect(() => parseMetricFrame(JSON.stringify(frame(bad)))).toThrow('游标');
  });
  it('maps actual fast fields without zero fill and exposes disk summaries', () => {
    const t = telemetry();
    const charts = telemetryCharts(t, time);
    expect(charts.find((c) => c.key === 'cpu')?.value).toBe('0.0%');
    expect(charts.find((c) => c.key === 'disk_io')?.value).toBe('未知 / 未知');
    expect(telemetryCharts(t, time + 180000).find((c) => c.key === 'cpu')?.value).toBe('未知');
  });
  it('uses exact df-style usage and renders unavailable capacity without a percent suffix', () => {
    expect(filesystemUsagePercent('250', '500')).toBe(34);
    expect(filesystemUsagePercent('9007199254740993', '9007199254740992')).toBe(51);
    expect(filesystemUsagePercent('0', '1')).toBe(0);
    expect(filesystemUsagePercent('1', '0')).toBe(100);
    expect(filesystemUsagePercent('0', '0')).toBeNull();
    expect(filesystemUsagePercent('1', undefined)).toBeNull();
    const t = telemetry();
    expect(telemetryCharts(t, time).find((c) => c.key === 'disk')?.detail).toBe('使用率未知');
    if (t.full)
      Object.assign(t.full, { disk_used: '250', disk_total: '1000', disk_available: '500' });
    expect(telemetryCharts(t, time).find((c) => c.key === 'disk')?.detail).toBe('使用率 34%');
  });
  it('calculates percentages with exact counters and leaves unavailable ratios unknown', () => {
    expect(decimalPercent('4503599627370496', '9007199254740993')).toBe(50);
    expect(decimalPercent('0', '0')).toBeNull();
  });
});

it('retains unchanged groups and every new point, and clears them on reset', () => {
  const initial = snapshot();
  const current = mergeMetricFrame({}, frame(initial));
  const update = telemetry();
  update.sequence = 3;
  update.reset = false;
  if (!update.fast) throw new Error('missing fixture fast group');
  update.fast = { ...update.fast, cpu_percent: 40 };
  update.full = undefined;
  update.settings = undefined;
  update.points = [2, 3].map((sequence) => ({
    sequence,
    sample_sequence: String(sequence),
    at,
    received_at: at,
    values: { cpu_percent: sequence === 2 ? 20 : 40 },
  }));
  const merged = mergeMetricFrame(
    current,
    parseMetricFrame(JSON.stringify(frame(snapshot(update)))),
  );
  expect(merged.n.telemetry?.fast?.cpu_percent).toBe(40);
  expect(merged.n.telemetry?.full).toEqual(initial.telemetry?.full);
  expect(merged.n.telemetry?.settings).toEqual(initial.telemetry?.settings);
  expect(merged.n.telemetry?.points.map((p) => p.values.cpu_percent)).toEqual([20, 40]);
  expect(mergeMetricFrame(merged, frame(snapshot(update))).n.telemetry?.points).toHaveLength(2);
  update.reset = true;
  expect(mergeMetricFrame(merged, frame(snapshot(update))).n.telemetry?.full).toBeUndefined();
});

it('accepts TCP batches and rejects malformed measurements', () => {
  const value = telemetry();
  const full = value.full;
  if (!full) throw new Error('missing fixture');
  const probe = { target: 'example.com:443', ping: 12, loss: 16 };
  full.tcp_probes = { sampled_at: at, targets: [probe] };
  expect(isTelemetrySnapshot(value)).toBe(true);
  for (const bad of [
    { ...probe, loss: 101 },
    { ...probe, loss: 16.5 },
    { ...probe, ping: -0.5 },
    { ...probe, ping: -1 },
    { ...probe, loss: 100 },
  ]) {
    full.tcp_probes = { sampled_at: at, targets: [bad] };
    expect(isTelemetrySnapshot(value)).toBe(false);
  }
  full.tcp_probes = { sampled_at: at, targets: [{ ...probe, ping: -1, loss: 100 }] };
  expect(isTelemetrySnapshot(value)).toBe(true);
  full.tcp_probes = { sampled_at: at, targets: [probe, probe] };
  expect(isTelemetrySnapshot(value)).toBe(false);
});

it('validates daily traffic and clears yesterday on a null update', () => {
  const snapshot = telemetry();
  snapshot.daily_traffic = {
    day_start: at,
    day_end: '2026-01-02T00:00:00Z',
    sampled_at: at,
    rx_bytes: '9007199254740993',
    tx_bytes: '12',
    revision: 1,
    quality: 1,
  };
  expect(isTelemetrySnapshot(snapshot)).toBe(true);
  expect(
    isTelemetrySnapshot({
      ...snapshot,
      daily_traffic: { ...snapshot.daily_traffic, rx_bytes: '-1' },
    }),
  ).toBe(false);
  expect(isTelemetrySnapshot({ ...snapshot, daily_traffic: null })).toBe(true);
});

it('keeps system memory separate from scoped cgroup budgets and preserves unknown counters', () => {
  const value = telemetry();
  if (!value.full) throw new Error('missing full fixture');
  const node = { scope: 'node', current: '17', max: '134217728' } as const;
  value.full.resources = {
    memory: { scope: 'service', current: '0' },
    node_memory: node,
    agent_rss_bytes: '12345',
  };
  expect(isTelemetrySnapshot(value)).toBe(true);
  for (const resources of [
    {},
    { memory: { ...node, current: 17 } },
    { node_memory: node },
    { memory: { ...node, scope: 'host' } },
  ]) {
    expect(isTelemetrySnapshot({ ...value, full: { ...value.full, resources } })).toBe(false);
  }
});
