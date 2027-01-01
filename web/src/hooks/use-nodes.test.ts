import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import type { NodeListItem, NodeRecord } from '@/api/nodes';
import type { ServerEvent } from '@/hooks/realtime';
import { NodeSnapshots } from './node-snapshots';

// Stateful hook harness: re-render explicitly after effects/events settle.
const h = vi.hoisted(() => ({
  slots: [] as {
    value?: unknown;
    current?: unknown;
    deps?: unknown[];
    fn?: unknown;
    cleanup?: (() => void) | undefined;
  }[],
  cursor: 0,
  effects: [] as (() => void)[],
  connection: { enabled: true, initialized: false, generation: 0, connected: false },
  listener: (_event: ServerEvent) => {},
  list: vi.fn(),
  report: vi.fn(),
  live: { items: {}, refresh: vi.fn() },
}));
vi.mock('react', () => ({
  useState(initial: unknown) {
    const i = h.cursor++;
    if (!(i in h.slots)) h.slots[i] = { value: initial };
    return [
      h.slots[i].value,
      (v: unknown) => {
        h.slots[i].value = typeof v === 'function' ? v(h.slots[i].value) : v;
      },
    ];
  },
  useRef(initial: unknown) {
    const i = h.cursor++;
    h.slots[i] ??= { current: initial };
    return h.slots[i];
  },
  useCallback(fn: unknown, deps: unknown[]) {
    const i = h.cursor++;
    const old = h.slots[i];
    if (!old || deps.some((d, j) => d !== old.deps?.[j])) h.slots[i] = { fn, deps };
    return h.slots[i].fn;
  },
  useMemo(fn: () => unknown, deps: unknown[]) {
    const i = h.cursor++;
    const old = h.slots[i];
    if (!old || deps.some((d, j) => d !== old.deps?.[j])) h.slots[i] = { value: fn(), deps };
    return h.slots[i].value;
  },
  useEffect(fn: () => (() => void) | undefined, deps: unknown[]) {
    const i = h.cursor++;
    const old = h.slots[i];
    if (!old || deps.some((d, j) => d !== old.deps?.[j])) {
      h.effects.push(() => {
        old?.cleanup?.();
        h.slots[i] = { deps, cleanup: fn() };
      });
    }
  },
}));
const snapshots = new NodeSnapshots();
vi.mock('@/hooks/session-snapshots-context', () => ({ useNodeSnapshots: () => snapshots }));
vi.mock('@/api/nodes', () => ({ listAllNodes: h.list }));
vi.mock('@/hooks/realtime', () => ({
  useRealtimeConnection: () => h.connection,
  useServerEvent: (listener: typeof h.listener) => {
    h.listener = listener;
  },
}));
vi.mock('@/hooks/use-live-metrics', () => ({ useListMetrics: () => h.live }));
vi.mock('@/hooks/use-toast-feedback', () => ({ useToastFeedback: () => ['', h.report] }));

import { useNodes } from './use-nodes';

function render() {
  h.cursor = 0;
  // biome-ignore lint/correctness/useHookAtTopLevel: Explicit hook harness.
  const value = useNodes();
  for (const effect of h.effects.splice(0)) effect();
  return value;
}
const node: NodeRecord = {
  id: 'n',
  name: 'Node',
  kind: 'vps',
  state: 'online',
  last_seen_at: '',
  os: '',
  arch: '',
  agent_version: '',
  engines: [],
};
async function settle() {
  for (let i = 0; i < 8; i++) await Promise.resolve();
}
beforeEach(() => {
  vi.useFakeTimers();
  snapshots.clear();
  h.live.items = {};
  h.slots = [];
  h.effects = [];
  h.connection = { enabled: true, initialized: false, generation: 0, connected: false };
  h.list.mockReset().mockResolvedValue([node]);
});
afterEach(() => {
  for (const slot of h.slots) slot?.cleanup?.();
  vi.useRealTimers();
});
it('loads once after settings and first ready, then resynchronizes on reconnect', async () => {
  render();
  expect(h.list).not.toHaveBeenCalled();
  h.connection.initialized = true;
  render();
  h.connection.generation = 1;
  h.connection.connected = true;
  render();
  await settle();
  await vi.advanceTimersByTimeAsync(3000);
  expect(h.list).toHaveBeenCalledTimes(1);
  expect(h.list).toHaveBeenCalledWith(expect.any(AbortSignal), true, 100);
  expect(render().nodes).toEqual([node]);
  await render().created();
  expect(h.list).toHaveBeenCalledTimes(1);
  h.connection.generation++;
  render();
  await settle();
  expect(h.list).toHaveBeenCalledTimes(2);
});
it('refreshes a new node once when the socket is connected but updates are off', async () => {
  h.connection = { enabled: false, initialized: true, generation: 1, connected: true };
  render();
  await settle();
  h.list.mockResolvedValue([node, { ...node, id: 'added' }]);
  await render().created();
  expect(h.list).toHaveBeenCalledTimes(2);
  expect(render().nodes.map((item) => item.id)).toEqual(['n', 'added']);
});

it('rechecks an in-flight inventory after creation without push', async () => {
  h.connection = { enabled: false, initialized: true, generation: 1, connected: true };
  let resolve!: (items: NodeRecord[]) => void;
  h.list.mockImplementationOnce(
    () =>
      new Promise<NodeRecord[]>((done) => {
        resolve = done;
      }),
  );
  const created = render().created();
  h.list.mockResolvedValue([node, { ...node, id: 'added' }]);
  resolve([node]);
  await created;
  expect(h.list).toHaveBeenCalledTimes(2);
  expect(render().nodes.map((item) => item.id)).toEqual(['n', 'added']);
});

it('does not repeat the inventory for a delayed ready or settings acknowledgement', async () => {
  h.connection = { enabled: false, initialized: true, generation: 0, connected: false };
  render();
  h.connection.generation = 1;
  h.connection.connected = true;
  render();
  await settle();
  h.connection.enabled = true;
  render();
  await settle();
  expect(h.list).toHaveBeenCalledTimes(1);
  h.connection.generation++;
  render();
  await settle();
  expect(h.list).toHaveBeenCalledTimes(2);
});
it('coalesces manual refreshes and preserves engine updates arriving during a read', async () => {
  h.connection = { enabled: false, initialized: true, generation: 0, connected: false };
  let resolve!: (items: NodeListItem[]) => void;
  h.list.mockImplementationOnce(
    () =>
      new Promise<NodeListItem[]>((done) => {
        resolve = done;
      }),
  );
  const data = render();
  const first = data.refresh();
  const second = data.refresh();
  expect(first).toBe(second);
  const updated = { ...node, engines: [{ name: 'realm', version: '2.9.6' }] };
  h.listener({ type: 'change', change: { kind: 'node', node_id: 'n', node: updated } });
  const metrics = {
    received_at: '2026-11-29T12:00:00Z',
    expires_at: '2026-11-29T12:02:00Z',
    cpu: 0,
    memory: null,
  };
  resolve([{ ...node, metrics }]);
  await first;
  expect(render().nodes[0].engines).toEqual(updated.engines);
  expect(h.list).toHaveBeenCalledTimes(1);
  h.listener({ type: 'change', change: { kind: 'node', node_id: 'n', node } });
  expect(render().nodes[0]).toMatchObject({ engines: [], metrics });
  h.live.items = { n: { ...metrics, received_at: '2026-11-29T11:59:00Z', cpu: 50 } };
  expect(render().nodes[0].metrics?.cpu).toBe(0);
  h.live.items = { n: { ...metrics, received_at: '2026-11-29T12:01:00Z', cpu: null } };
  render();
  expect(render().nodes[0].metrics?.cpu).toBeNull();
  h.live.items = {};
  render();
  expect(render().nodes[0].metrics?.received_at).toBe('2026-11-29T12:01:00Z');
  expect(h.list).toHaveBeenCalledTimes(1);
});
it('coalesces collection invalidations into one trailing read without cancelling pagination', async () => {
  h.connection = { enabled: false, initialized: true, generation: 0, connected: false };
  let resolve!: (items: NodeRecord[]) => void;
  h.list.mockImplementationOnce(
    () =>
      new Promise<NodeRecord[]>((done) => {
        resolve = done;
      }),
  );
  render();
  for (let i = 0; i < 3; i++) h.listener({ type: 'change', change: { kind: 'nodes' } });
  h.list.mockResolvedValue([node, { ...node, id: 'new' }]);
  resolve([node]);
  await settle();
  expect(h.list).toHaveBeenCalledTimes(2);
  expect(render().nodes.map((n) => n.id)).toEqual(['n', 'new']);
});
it('loads via REST when the initial WebSocket cannot connect', async () => {
  h.connection.initialized = true;
  render();
  await vi.advanceTimersByTimeAsync(3000);
  expect(h.list).toHaveBeenCalledTimes(1);
  expect(render().loaded).toBe(true);
  // A late connection with push enabled still needs to cover the gap.
  h.connection.generation = 1;
  render();
  await settle();
  expect(h.list).toHaveBeenCalledTimes(2);
});

it('discards a read invalidated by a write and revalidates once without a WS event', async () => {
  h.connection = { enabled: false, initialized: true, generation: 0, connected: false };
  snapshots.saveList([node], snapshots.version);
  let finish!: (items: NodeListItem[]) => void;
  h.list.mockResolvedValueOnce([{ ...node, name: 'Stale' }]).mockImplementationOnce(
    () =>
      new Promise<NodeListItem[]>((resolve) => {
        finish = resolve;
      }),
  );
  const data = render();
  snapshots.afterWrite('/nodes/n/settings');
  const refresh = data.refresh();
  await settle();
  expect(h.list).toHaveBeenCalledTimes(2);
  expect(render().nodes[0].name).toBe(node.name);
  expect(snapshots.list()).toBeUndefined();
  finish([{ ...node, name: 'Updated' }]);
  await refresh;
  expect(render().nodes[0].name).toBe('Updated');
  expect(snapshots.list()?.[0].name).toBe('Updated');
});

it('renders a snapshot immediately while revalidating and never regresses live metrics', async () => {
  const metrics = {
    received_at: '2026-11-29T12:10:00Z',
    expires_at: '2026-11-29T12:12:00Z',
    cpu: 10,
    memory: null,
  };
  snapshots.saveList([{ ...node, metrics }], snapshots.version);
  const initial = render();
  expect(initial.loaded).toBe(true);
  expect(initial.loading).toBe(false);
  expect(initial.nodes[0].metrics?.cpu).toBe(10);
  expect(h.list).not.toHaveBeenCalled();
  h.connection = { enabled: true, initialized: true, generation: 1, connected: true };
  h.list.mockResolvedValueOnce([
    {
      ...node,
      name: 'Updated',
      metrics: { ...metrics, received_at: '2026-11-29T12:09:00Z', cpu: 60 },
    },
  ]);
  render();
  await settle();
  expect(render().nodes[0]).toMatchObject({ name: 'Updated', metrics });
  h.live.items = { n: { ...metrics, received_at: '2026-11-29T12:11:00Z', cpu: 20 } };
  render();
  expect(snapshots.list()?.[0].metrics?.cpu).toBe(20);
  h.connection.generation++;
  h.list.mockRejectedValueOnce(new Error('offline'));
  render();
  await settle();
  expect(render().nodes[0].metrics?.cpu).toBe(20);
  expect(h.report).toHaveBeenCalledWith('offline');
});

it('keeps an explicit clear through a delayed read and accepts the next fresh sample', async () => {
  const metrics = {
    received_at: '2026-11-29T12:01:00Z',
    expires_at: '2026-11-29T12:02:00Z',
    cpu: 91,
    memory: 76,
  };
  snapshots.saveList([{ ...node, metrics }], snapshots.version);
  const empty = {
    received_at: '0001-01-01T00:00:00Z',
    expires_at: '0001-01-01T00:00:00Z',
    cpu: null,
    memory: null,
  };
  let resolve!: (rows: NodeListItem[]) => void;
  h.list.mockReturnValueOnce(
    new Promise<NodeListItem[]>((done) => {
      resolve = done;
    }),
  );
  const pending = render().refresh();
  h.live.items = { n: empty };
  const check = (cpu: number | null) => {
    expect(render().nodes[0].metrics?.cpu).toBe(cpu);
    expect(snapshots.overviewMetrics('n')?.cpu).toBe(cpu);
  };
  check(null);
  resolve([{ ...node, metrics }]);
  await pending;
  check(null);
  h.live.items = { n: metrics };
  check(null);
  const fresh = { ...metrics, received_at: '2026-11-29T12:01:02Z', cpu: 25 };
  h.live.items = { n: fresh };
  check(25);
  h.live.items = { n: { ...metrics, cpu: 80 } };
  check(25);
});

it('allows a newer inventory to recover after a clear without replaying unchanged stream entries', async () => {
  const metrics = {
    received_at: '2026-11-29T12:01:00Z',
    expires_at: '2026-11-29T12:02:00Z',
    cpu: 91,
    memory: 76,
  };
  snapshots.saveList([{ ...node, metrics }], snapshots.version);
  const empty = {
    received_at: '0001-01-01T00:00:00Z',
    expires_at: '0001-01-01T00:00:00Z',
    cpu: null,
    memory: null,
  };
  h.live.items = { n: empty };
  expect(render().nodes[0].metrics?.cpu).toBeNull();
  h.list.mockResolvedValueOnce([
    { ...node, metrics: { ...metrics, cpu: 5, received_at: '2026-11-29T12:01:03Z' } },
  ]);
  await render().refresh();
  h.live.items = { n: empty, other: metrics };
  expect(render().nodes[0].metrics?.cpu).toBe(5);
  expect(snapshots.overviewMetrics('n')?.cpu).toBe(5);
});

it('retains a clear when returning to a cached inventory before older frames or reads', async () => {
  const metrics = {
    received_at: '2026-11-29T12:01:00Z',
    expires_at: '2026-11-29T12:02:00Z',
    cpu: 91,
    memory: null,
  };
  snapshots.saveList([{ ...node, metrics }], snapshots.version);
  h.live.items = {
    n: {
      cpu: null,
      memory: null,
      received_at: '0001-01-01T00:00:00Z',
      expires_at: '0001-01-01T00:00:00Z',
    },
  };
  expect(render().nodes[0].metrics?.cpu).toBeNull();
  for (const slot of h.slots) slot?.cleanup?.();
  h.slots = [];
  h.live.items = { n: metrics };
  expect(render().nodes[0].metrics?.cpu).toBeNull();
  h.list.mockResolvedValueOnce([{ ...node, metrics }]);
  await render().refresh();
  expect(render().nodes[0].metrics?.cpu).toBeNull();
  h.live.items = { n: { ...metrics, cpu: 27, received_at: '2026-11-29T12:01:02Z' } };
  expect(render().nodes[0].metrics?.cpu).toBe(27);
  expect(snapshots.overviewMetrics('n')?.cpu).toBe(27);
});

it('only replaces the row with changed metrics across visible scopes', () => {
  const metrics = {
    received_at: '2026-11-29T12:01:00Z',
    expires_at: '2026-11-29T12:02:00Z',
    cpu: 51,
    memory: null,
  };
  const nodes = Array.from({ length: 200 }, (_, i) => ({ ...node, id: String(i), metrics }));
  snapshots.saveList(nodes, snapshots.version);
  for (let offset = 0; offset < 200; offset += 10) {
    h.live.items = Object.fromEntries(
      nodes.slice(offset, offset + 10).map((row) => [row.id, { ...metrics, cpu: 11 }]),
    );
    render();
  }
  const before = render().nodes;
  h.live.items = { '199': { ...metrics, cpu: 44, received_at: '2026-11-29T12:01:01Z' } };
  const after = render().nodes;
  expect(after.filter((row, i) => row !== before[i]).map((row) => row.id)).toEqual(['199']);
  expect(after[199].metrics?.cpu).toBe(44);
});
