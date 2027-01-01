import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { BrowserSocket } from './browser-socket';

class Socket {
  static all: Socket[] = [];
  sent: Record<string, unknown>[] = [];
  onopen?: () => void;
  onmessage?: (event: { data: string }) => void;
  onclose?: (event: { code: number }) => void;
  constructor() {
    Socket.all.push(this);
  }
  send(raw: string) {
    this.sent.push(JSON.parse(raw));
  }
  close(code = 1000) {
    this.onclose?.({ code });
  }
  frame(value: unknown) {
    this.onmessage?.({ data: JSON.stringify(value) });
  }
  ready() {
    this.onopen?.();
    this.frame({ type: 'event', event: 'ready' });
  }
}
let client: BrowserSocket;
beforeEach(() => {
  vi.useFakeTimers();
  Socket.all = [];
  vi.stubGlobal('WebSocket', Socket);
  vi.stubGlobal('location', { origin: 'https://panel.example' });
  client = new BrowserSocket('csrf');
  client.start();
});
afterEach(() => {
  client.stop();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});
describe('browser multiplexed transport', () => {
  it('switches subscriptions on one socket and rejects stale metric frames', () => {
    const listener = vi.fn();
    client.subscribe(listener);
    const socket = Socket.all[0];
    socket.ready();
    client.setContext('node', true);
    const old = client.setMetrics('node=node&view=overview');
    const current = client.setMetrics('node=node&view=live');
    socket.frame({ type: 'event', event: 'metrics', generation: old, data: {} });
    socket.frame({ type: 'event', event: 'metrics', generation: current, data: {} });
    expect(Socket.all).toHaveLength(1);
    expect(listener.mock.calls.filter(([event]) => event.event === 'metrics')).toHaveLength(1);
  });
  it('correlates concurrent results and preserves server error codes', async () => {
    const socket = Socket.all[0];
    socket.ready();
    const a = client.request('getNode', { id: 'n', query: {} }, { timeoutMs: 1000 });
    const b = client.request('saveEngineDraft', { id: 'e', query: {} }, { timeoutMs: 1000 });
    const failed = expect(b).rejects.toMatchObject({ status: 409, code: 'engine_conflict' });
    socket.frame({
      type: 'response',
      id: 'r2',
      status: 409,
      data: { code: 'engine_conflict', message: '版本冲突' },
    });
    socket.frame({ type: 'response', id: 'r1', status: 200, data: { id: 'n' } });
    expect(await a).toEqual({ id: 'n' });
    await failed;
  });
  it('does not replay submitted mutations after reconnect', async () => {
    const socket = Socket.all[0];
    socket.ready();
    const request = client.request(
      'engineAction',
      { id: 'e', query: {}, body: { idempotency_key: 'k' } },
      { timeoutMs: 12000 },
    );
    const failed = expect(request).rejects.toMatchObject({ kind: 'network' });
    socket.close(1006);
    await failed;
    await vi.advanceTimersByTimeAsync(2000);
    Socket.all[1].ready();
    expect(Socket.all[1].sent.some((m) => m.type === 'request')).toBe(false);
  });
  it('removes canceled requests before handshake completion', async () => {
    const controller = new AbortController();
    const request = client.request(
      'getNode',
      { id: 'n', query: {} },
      { timeoutMs: 1000, signal: controller.signal },
    );
    const failed = expect(request).rejects.toBe('cancelled');
    controller.abort('cancelled');
    await failed;
    Socket.all[0].ready();
    expect(Socket.all[0].sent.some((m) => m.type === 'request')).toBe(false);
  });
});

it('shares change subscriptions, restores them on reconnect and removes the last consumer', async () => {
  const first = Socket.all[0];
  first.ready();
  expect(first.sent.at(-1)?.changes).toEqual([]);
  const changes = [{ kind: 'history', node_id: 'n' }];
  const removeA = client.subscribeChanges(changes);
  await Promise.resolve();
  const count = first.sent.length;
  const removeB = client.subscribeChanges(changes);
  await Promise.resolve();
  expect(first.sent).toHaveLength(count);
  removeA();
  await Promise.resolve();
  expect(first.sent).toHaveLength(count);
  first.close(1006);
  await vi.advanceTimersByTimeAsync(2000);
  const second = Socket.all[1];
  second.ready();
  expect(second.sent.at(-1)?.changes).toEqual(changes);
  removeB();
  await Promise.resolve();
  expect(second.sent.at(-1)?.changes).toEqual([]);
});

it('restores TCP history subscriptions and rejects obsolete generations', async () => {
  const first = Socket.all[0];
  first.ready();
  const listener = vi.fn();
  client.subscribe(listener);
  const old = client.setTCPHistory('n', '1h');
  const current = client.setTCPHistory('n', '6h');
  client.clearTCPHistory(old);
  await Promise.resolve();
  expect(first.sent.at(-1)?.tcp_history).toEqual({ node: 'n', range: '6h', generation: current });
  first.frame({ type: 'event', event: 'tcp_history', generation: old, data: {} });
  first.frame({ type: 'event', event: 'tcp_history', generation: current, data: {} });
  expect(listener.mock.calls.filter(([frame]) => frame.event === 'tcp_history')).toHaveLength(1);
  first.close(1006);
  await vi.advanceTimersByTimeAsync(2000);
  Socket.all[1].ready();
  expect(Socket.all[1].sent.at(-1)?.tcp_history).toEqual({
    node: 'n',
    range: '6h',
    generation: current,
  });
  client.clearTCPHistory(current);
  await Promise.resolve();
  expect(Socket.all[1].sent.at(-1)?.tcp_history).toBeUndefined();
});

it('keeps overview stats across range changes and restores only the latest subscription', async () => {
  const receive = vi.fn();
  client.subscribe(receive);
  client.setOverview('day', 'UTC');
  const first = Socket.all[0];
  first.ready();
  const old = first.sent.at(-1)?.overview as { generation: number; traffic_generation: number };
  client.setOverview('month', 'UTC');
  await Promise.resolve();
  const current = first.sent.at(-1)?.overview as typeof old;
  expect(current.generation).toBe(old.generation);
  expect(current.traffic_generation).not.toBe(old.traffic_generation);
  receive.mockClear();
  first.frame({ type: 'event', event: 'overview_traffic', generation: old.traffic_generation });
  first.frame({
    type: 'event',
    event: 'overview_traffic_error',
    generation: old.traffic_generation,
  });
  first.frame({ type: 'event', event: 'overview', generation: old.generation });
  expect(receive.mock.calls.map(([frame]) => frame.event)).toEqual(['overview']);
  first.close(1006);
  await vi.advanceTimersByTimeAsync(2000);
  const second = Socket.all[1];
  second.ready();
  expect(second.sent.at(-1)?.overview).toEqual(current);
  client.clearOverview();
  await Promise.resolve();
  expect(second.sent.at(-1)?.overview).toBeUndefined();
  receive.mockClear();
  second.frame({ type: 'event', event: 'overview', generation: old.generation });
  expect(receive).not.toHaveBeenCalled();
});

it('switches task pages without resubscribing the summary and ignores late frames', async () => {
  const socket = Socket.all[0];
  socket.ready();
  const summary = vi.fn(),
    old = vi.fn(),
    next = vi.fn();
  client.subscribeView('task_summary', {}, summary);
  const remove = client.subscribeView('task_page', { state: 'all', pageIndex: 1 }, old);
  await Promise.resolve();
  const views = socket.sent.at(-1)?.views as Record<string, { generation: number }>;
  remove();
  client.subscribeView('task_page', { state: 'queued', pageIndex: 2 }, next);
  await Promise.resolve();
  const current = socket.sent.at(-1)?.views as typeof views;
  expect(current.task_summary).toEqual(views.task_summary);
  socket.frame({
    type: 'event',
    event: 'task_page',
    generation: views.task_page.generation,
    data: { items: ['stale'] },
  });
  expect(next).not.toHaveBeenCalled();
  socket.frame({
    type: 'event',
    event: 'task_page',
    generation: current.task_page.generation,
    data: { items: ['current'] },
  });
  expect(next.mock.calls[0][0].data.items).toEqual(['current']);
  expect(old).not.toHaveBeenCalled();
  expect(summary).not.toHaveBeenCalled();
});

it('coalesces multiple subscription updates in the same microtask into one subscribe frame', async () => {
  const socket = Socket.all[0];
  socket.ready();
  const before = socket.sent.length;
  client.setContext('n1', true);
  client.setEngine('e1');
  client.setMetrics('node=n1&view=live');
  client.subscribeChanges([{ kind: 'nodes', all: true }]);
  expect(socket.sent).toHaveLength(before);
  await Promise.resolve();
  expect(socket.sent).toHaveLength(before + 1);
  expect(socket.sent.at(-1)).toMatchObject({
    type: 'subscribe',
    node: 'n1',
    engine: 'e1',
    scope: 'node=n1&view=live',
    changes: [{ kind: 'nodes', all: true }],
  });
});

it('sends a changed subscription before the first read and skips cancelled queued requests', async () => {
  const socket = Socket.all[0];
  socket.ready();
  const changes = [{ kind: 'node', node_id: 'n1' }];
  client.subscribeChanges(changes);
  const read = client.request('getNode', { id: 'n1', query: {} }, { timeoutMs: 1000 });
  const controller = new AbortController();
  const cancelled = client.request(
    'getNode',
    { id: 'n2', query: {} },
    { timeoutMs: 1000, signal: controller.signal },
  );
  controller.abort('superseded');
  await expect(cancelled).rejects.toBe('superseded');
  expect(socket.sent.slice(-2)).toMatchObject([
    { type: 'subscribe', changes },
    { type: 'request', method: 'getNode', id: 'r1' },
  ]);
  socket.frame({ type: 'response', id: 'r1', status: 200, data: { id: 'n1' } });
  await expect(read).resolves.toEqual({ id: 'n1' });
});

it('fences new requests before notifying subscribers about a terminal close', async () => {
  const socket = Socket.all[0];
  socket.ready();
  const read = () => client.request('getNode', { id: 'n', query: {} }, { timeoutMs: 12000 });
  const pending = expect(read()).rejects.toMatchObject({ kind: 'network' });
  let during: Promise<unknown> | undefined;
  client.subscribe((event) => {
    if (event.event === 'closed')
      during = expect(read()).rejects.toMatchObject({ kind: 'network' });
  });
  socket.close(1008);
  expect(during).toBeDefined();
  await Promise.all([pending, during, expect(read()).rejects.toMatchObject({ kind: 'network' })]);
  expect(vi.getTimerCount()).toBe(0);
  expect(socket.sent.filter((m) => m.type === 'request')).toHaveLength(1);
  const abort = new AbortController();
  abort.abort();
  await expect(
    client.request('getNode', { id: 'n', query: {} }, { signal: abort.signal, timeoutMs: 12000 }),
  ).rejects.toBe(abort.signal.reason);
  await vi.advanceTimersByTimeAsync(12000);
  expect(Socket.all).toHaveLength(1);
  client.start();
  const next = Socket.all[1];
  next.ready();
  const request = read();
  const message = next.sent.find((m) => m.type === 'request');
  expect(message).toBeDefined();
  next.frame({ type: 'response', id: message?.id, status: 200, data: { id: 'n' } });
  await expect(request).resolves.toMatchObject({ id: 'n' });
});
