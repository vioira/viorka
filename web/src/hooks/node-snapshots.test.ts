import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { NodeListItem } from '@/api/nodes';
import { NodeSnapshots } from './node-snapshots';
import { SnapshotCache } from './snapshot-cache';

const node: NodeListItem = {
  id: 'n1',
  name: 'Tokyo',
  state: 'online',
  kind: 'vps',
  os: 'debian',
  arch: 'amd64',
  agent_version: '1',
  last_seen_at: '',
};
const metrics = {
  received_at: '2026-11-29T12:00:00Z',
  expires_at: '2026-11-29T12:02:00Z',
  cpu: 12,
  memory: null,
};
beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
});

describe('authenticated inventory snapshots', () => {
  it('keeps a detached, node-specific overview preview only for the detail lifetime', () => {
    const cache = new NodeSnapshots();
    cache.saveList(
      [
        { ...node, metrics },
        { ...node, id: 'n2' },
      ],
      cache.version,
    );
    expect(cache.overviewMetrics('n2')).toBeUndefined();
    expect(cache.overviewMetrics('absent')).toBeUndefined();
    const preview = cache.overviewMetrics(node.id);
    if (!preview) throw new Error('Missing preview');
    preview.cpu = 92;
    expect(cache.overviewMetrics(node.id)?.cpu).toBe(12);
    vi.advanceTimersByTime(29_999);
    cache.applyMetrics({ n1: { ...metrics, cpu: 0 } });
    cache.saveDetail({ ...node, name: 'Changed' }, cache.version);
    expect(cache.overviewMetrics(node.id)?.cpu).toBe(0);
    expect(cache.detail(node.id)).not.toHaveProperty('monitoring');
    vi.advanceTimersByTime(1);
    expect(cache.detail(node.id)?.name).toBe('Changed');
    expect(cache.overviewMetrics(node.id)).toBeUndefined();
    expect(cache.list()?.[0].metrics?.cpu).toBe(0);
  });

  it('expires details separately and never extends the list lifetime on an event', () => {
    const cache = new NodeSnapshots();
    cache.saveList([{ ...node, metrics }], cache.version);
    expect(cache.detail(node.id)?.name).toBe(node.name);
    expect(cache.detail(node.id)).not.toHaveProperty('metrics');
    vi.advanceTimersByTime(30_000);
    expect(cache.detail(node.id)).toBeUndefined();
    cache.saveDetail({ ...node, name: 'Changed' }, cache.version);
    expect(cache.list()?.[0]).toMatchObject({ name: 'Changed', metrics });
    vi.advanceTimersByTime(29_999);
    cache.applyMetrics({ n1: { ...metrics, cpu: 80 } });
    cache.applyMetrics({ n1: { ...metrics, cpu: 10, received_at: '2026-11-29T11:59:00Z' } });
    expect(cache.list()?.[0].metrics?.cpu).toBe(80);
    expect(cache.detail(node.id)?.name).toBe('Changed');
    vi.advanceTimersByTime(1);
    expect(cache.list()).toBeUndefined();
    expect(cache.detail(node.id)).toBeUndefined();
  });

  it('keeps older frames and list reads from reviving cleared previews until expiry', () => {
    const cache = new NodeSnapshots();
    const empty = {
      cpu: null,
      memory: null,
      received_at: '0001-01-01T00:00:00Z',
      expires_at: '0001-01-01T00:00:00Z',
    };
    cache.saveList([{ ...node, metrics }], cache.version);
    cache.applyMetrics({ n1: empty });
    cache.applyMetrics({ n1: empty });
    cache.applyMetrics({ n1: metrics });
    expect(cache.overviewMetrics('n1')?.cpu).toBeNull();
    cache.saveList([{ ...node, metrics }], cache.version);
    expect(cache.overviewMetrics('n1')?.cpu).toBeNull();
    cache.saveList(
      [{ ...node, metrics: { ...metrics, cpu: 13, received_at: '2026-11-29T12:00:01Z' } }],
      cache.version,
    );
    expect(cache.overviewMetrics('n1')?.cpu).toBe(13);
    cache.applyMetrics({ n1: empty });
    vi.advanceTimersByTime(60_000);
    cache.saveList([{ ...node, metrics }], cache.version);
    expect(cache.overviewMetrics('n1')?.cpu).toBe(12);
  });

  it('only copies display fields into an isolated instance', () => {
    const cache = new NodeSnapshots();
    const raw = {
      ...node,
      token: 'secret',
      monitoring: { received_at: metrics.received_at, history: [], stale: false },
      engines: [{ name: 'realm', version: '1', password: 'secret' }],
      metrics: { ...metrics, csrf_token: 'secret' },
    };
    cache.saveList([raw], cache.version);
    cache.saveDetail(raw, cache.version);
    raw.engines[0].version = 'changed';
    const copy = cache.list()?.[0];
    if (!copy) throw new Error('Expected a warm inventory');
    copy.name = 'changed';
    const encoded = JSON.stringify([cache.detail('n1'), cache.overviewMetrics('n1'), cache.list()]);
    expect(encoded).not.toMatch(/secret|monitoring|changed/);
    expect(encoded).toContain('realm');
    expect(new NodeSnapshots().list()).toBeUndefined();
  });

  it.each([
    '/nodes',
    '/node-categories/members',
    '/users/u/engine-access/n1',
    '/nodes/n1/settings',
    '/auth/logout',
    '/auth/logout-all',
  ])('fences pending reads after %s', (path) => {
    const cache = new NodeSnapshots();
    const version = cache.version;
    cache.saveList([{ ...node, metrics }], version);
    cache.saveDetail(node, version);
    cache.afterWrite('/notifications/seen');
    expect(cache.list()).toHaveLength(1);
    cache.afterWrite(path);
    cache.saveList([{ ...node, metrics }], version);
    cache.saveDetail(node, version);
    expect(cache.list()).toBeUndefined();
    expect(cache.detail('n1')).toBeUndefined();
    expect(cache.overviewMetrics('n1')).toBeUndefined();
  });

  it('never presents a partial inventory and bounds retained detail entries', () => {
    const cache = new NodeSnapshots();
    cache.saveList([], cache.version);
    expect(cache.list()).toEqual([]);
    cache.saveList(Array(2049).fill(node), cache.version);
    expect(cache.list()).toBeUndefined();
    for (let i = 0; i <= 32; i++) cache.saveDetail({ ...node, id: String(i) }, cache.version);
    expect(cache.detail('0')).toBeUndefined();
    expect(cache.detail('32')?.id).toBe('32');
  });
});

it('keeps the most recently written keys and ignores updates after expiry', () => {
  const cache = new SnapshotCache<number>(2, 100);
  for (const key of ['a', 'b', 'a', 'c']) cache.write(key, 1, cache.version);
  expect(cache.read('b')).toBeUndefined();
  expect(cache.read('a')).toBe(1);
  vi.advanceTimersByTime(100);
  const patch = vi.fn();
  cache.update('a', patch);
  expect(patch).not.toHaveBeenCalled();
});
