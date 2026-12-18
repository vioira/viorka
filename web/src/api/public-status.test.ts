import { describe, expect, it } from 'vitest';
import type { MetricTrend, MetricTrends } from './metric-trends';
import {
  applyStatusDelta,
  reconcileStatusSnapshot,
  type StatusNode,
  type StatusPage,
} from './public-status';

describe('公开状态增量', () => {
  const base: StatusNode = {
    id: 'one',
    alias: '公开节点',
    online: true,
    country: '',
    os: '',
    group: '',
    tags: [],
    ipv4: false,
    ipv6: false,
    ip_at: null,
    uptime: 120,
    uptime_at: null,
    price: null,
    currency: '',
    months: null,
    expires: null,
    lifetime: null,
    fast: null,
    full: null,
    lines: [],
    speeds: [],
  };

  it('全量校准按 ID 复用未变化的节点和线路，严格遵循新快照的顺序、删除和字段缺省', () => {
    const lines = [1, 2].map((slot) => ({
      slot,
      name: `线路 ${slot}`,
      latest: { at: '2026-12-18T00:00:00Z', ping: 23, loss: 0 },
      history: [],
    }));
    const nodes = ['a', 'b', 'c'].map((id) => ({
      ...base,
      id,
      alias: id,
      lines,
      speeds: [{ at: '2026-12-18T00:00:00Z', rx: 123, tx: 456 }],
      lifetime: { start: '2026-12-01T00:00:00Z', rx: '123', tx: '456', partial: false },
      city: 'Tokyo',
      tags: ['JP'],
    }));
    const previous: StatusPage = {
      at: '2026-12-18T00:00:00Z',
      live: true,
      nodes,
      rates: { day: '', quotes: null },
    };
    const unchanged = structuredClone(previous);
    unchanged.at = '2026-12-18T00:00:03Z';
    expect(reconcileStatusSnapshot(previous, unchanged).nodes).toBe(nodes);
    const next = structuredClone(unchanged);
    next.nodes = [next.nodes[1], next.nodes[0], { ...next.nodes[2], id: 'd' }];
    delete next.nodes[1].city;
    next.nodes[1].lines = [next.nodes[1].lines[0], { ...next.nodes[1].lines[1], latest: null }];
    const merged = reconcileStatusSnapshot(previous, next);
    expect(merged).toEqual(next);
    expect(merged.nodes[0]).toBe(nodes[1]);
    expect(merged.nodes[1]).not.toBe(nodes[0]);
    expect(merged.nodes[1].speeds).toBe(nodes[0].speeds);
    expect(merged.nodes[1].lifetime).toBe(nodes[0].lifetime);
    expect(merged.nodes[1].lines[0]).toBe(lines[0]);
    expect(merged.nodes[1].lines[1]).not.toBe(lines[1]);
    expect(merged.nodes[2]).toBe(next.nodes[2]);
    expect(nodes[0].city).toBe('Tokyo');
    expect(
      applyStatusDelta(previous, { at: next.at, nodes: { a: { lines: structuredClone(lines) } } })
        .nodes[0],
    ).toBe(nodes[0]);
  });

  it('按节点替换变化字段并滚动速率窗口，保留原有顺序和其它节点', () => {
    const point = (second: number) => ({
      at: new Date(second * 1000).toISOString(),
      rx: second,
      tx: null,
    });
    const node = { ...base, uptime_at: point(1).at, speeds: [point(1), point(2)] };
    const other = { ...node, id: 'two' };
    const page: StatusPage = {
      at: point(2).at,
      nodes: [other, node],
      rates: { day: '', quotes: null },
      live: true,
    };
    const result = applyStatusDelta(page, {
      at: point(3).at,
      nodes: { one: { uptime: null, speeds_drop: 1, speeds_append: [point(3)] } },
    });
    expect(result.nodes[0]).toBe(other);
    expect(result.nodes[1]).toEqual({ ...node, uptime: null, speeds: [point(2), point(3)] });
    expect(page.nodes[1].speeds).toEqual([point(1), point(2)]);
    expect(result.at).toBe(point(3).at);
    expect(result.rates).toBe(page.rates);
  });

  it('只合并目标节点的曲线，重连基线替换旧点', () => {
    const node = base;
    const other = { ...base, id: 'two' };
    const page: StatusPage = {
      at: '',
      live: true,
      nodes: [node, other],
      rates: { day: '', quotes: null },
    };
    const point = (id: string, at: number) => ({
      id,
      at: new Date(at).toISOString(),
      source: 'live' as const,
      values: { cpu: at },
    });
    const a = point('a', 1),
      b = point('b', 2),
      c = point('c', 3);
    const cpu: MetricTrend = {
      reset: true,
      period_seconds: 30,
      statistic: 'mean',
      points: [a, b],
      removed_ids: [],
    };
    const applyStatusTrends = (baseline: StatusPage, id: string, charts: MetricTrends) =>
      applyStatusDelta(baseline, { at: baseline.at, nodes: { [id]: { metric_trends: charts } } });
    const seed = applyStatusTrends(page, node.id, { cpu });
    const next = applyStatusTrends(seed, node.id, {
      cpu: { ...cpu, reset: false, points: [c], removed_ids: ['a'] },
    });
    expect(next.nodes[0].metric_trends?.cpu.points).toEqual([b, c]);
    expect(next.nodes[1]).toBe(other);
    expect(applyStatusTrends(next, node.id, { cpu }).nodes[0].metric_trends?.cpu.points).toEqual([
      a,
      b,
    ]);
    expect(seed.nodes[0].metric_trends?.cpu.points).toEqual([a, b]);
  });
});
