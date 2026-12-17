import { act, type ReactNode } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { BrowserSocket } from '@/api/browser-socket';
import { ApiError, type ApiTransport, apiRequest, installApiTransport } from '@/api/client';
import { listOutbounds, type Outbound } from '@/api/outbounds';
import { useOverview } from '@/views/home/use-overview';
import { type TaskWindow, useTasks } from '@/views/tasks/use-tasks';
import {
  RealtimeContext,
  RealtimeSubscribeContext,
  SocketContext,
  type SubscribeFn,
} from './realtime-context';
import { SessionSnapshotsProvider, useSessionSnapshots } from './session-snapshots-context';
import { useListChanges, useRecoveryChanges } from './use-list-changes';
import { useMemberList } from './use-member-list';
import { useSnapshotPage } from './use-snapshot';

const report = vi.hoisted(() => vi.fn());
vi.mock('@/components/arc/toast-stack/toast-stack', () => ({
  useToastStack: () => ({ toast: report, dismiss: report }),
}));
vi.mock('./use-toast-feedback', () => ({ useToastFeedback: () => ['', report] }));

// Render hooks with real React effects. No host elements are rendered, so
// the root only needs the event target and document used by React DOM.
let root: Root;
let socket: BrowserSocket;
let transport: ReturnType<typeof vi.fn<ApiTransport>>;
let uninstall: () => void;
let doc: EventTarget & { hidden: boolean };
type Generation = { generation: number };
type Subscription = {
  enabled: boolean;
  views: { task_page: Generation; task_summary: Generation };
  overview: Generation & { traffic_generation: number; timezone: string };
};
let sent: Subscription[];
function subscription() {
  const last = sent.at(-1);
  if (!last) throw new Error('Missing subscription');
  return last;
}
function pendingRead() {
  let resolve!: (data: unknown) => void;
  let reject!: (reason: Error) => void;
  const promise = new Promise<unknown>((yes, no) => {
    resolve = yes;
    reject = no;
  });
  return { promise, resolve, reject };
}
let wire: { onmessage: (event: { data: string }) => void };
const frame = (event: string, data?: unknown, generation?: number) =>
  wire.onmessage({ data: JSON.stringify({ type: 'event', event, data, generation }) });
async function render(children: ReactNode, owner = 'admin') {
  await act(async () => {
    root.render(
      <SocketContext.Provider key={owner} value={socket}>
        <SessionSnapshotsProvider>{children}</SessionSnapshotsProvider>
      </SocketContext.Provider>,
    );
  });
}

beforeEach(() => {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true);
  doc = Object.assign(new EventTarget(), { hidden: false });
  vi.stubGlobal('document', doc);
  vi.stubGlobal('window', { HTMLIFrameElement: class {} });
  vi.stubGlobal('location', { origin: 'http://127.0.0.1' });
  sent = [];
  vi.stubGlobal(
    'WebSocket',
    class {
      onmessage!: (event: { data: string }) => void;
      constructor() {
        wire = this;
      }
      send(message: string) {
        sent.push(JSON.parse(message));
      }
      close() {}
    },
  );
  root = createRoot(
    Object.assign(new EventTarget(), {
      nodeType: 1,
      tagName: 'DIV',
      ownerDocument: doc,
    }) as unknown as HTMLElement,
  );
  socket = new BrowserSocket('test');
  socket.start();
  socket.setContext('', false);
  frame('ready');
  transport = vi.fn<ApiTransport>();
  uninstall = installApiTransport(transport);
});
afterEach(async () => {
  await act(async () => root.unmount());
  socket.stop();
  uninstall();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  report.mockClear();
});

function Lists({
  refresh,
  recovery,
  patch,
}: {
  refresh: () => void;
  recovery: () => void;
  patch: () => void;
}) {
  useListChanges(refresh, true, true);
  useRecoveryChanges(true, recovery, patch);
  return null;
}

it('pauses list changes and recovery patches without polling while hidden, disabled or unmounted', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  const refresh = vi.fn();
  const recovery = vi.fn();
  const patch = vi.fn();
  const stop = vi.fn();
  const subscribe = vi.fn<SubscribeFn>().mockReturnValue(stop);
  const show = (enabled: boolean) =>
    render(
      <RealtimeContext.Provider
        value={{ enabled, initialized: true, generation: 1, connected: true, subscribe }}
      >
        <RealtimeSubscribeContext.Provider value={subscribe}>
          <Lists refresh={refresh} recovery={recovery} patch={patch} />
        </RealtimeSubscribeContext.Provider>
      </RealtimeContext.Provider>,
    );
  await show(false);
  expect(subscribe).not.toHaveBeenCalled();
  await show(true);
  const changes = subscribe.mock.calls[0][0];
  const badge = subscribe.mock.calls[1][0];
  const event = { type: 'change' as const, change: { kind: 'tasks' } };
  changes(event);
  changes(event);
  vi.advanceTimersByTime(150);
  expect(refresh).toHaveBeenCalledTimes(1);
  badge({ type: 'change', change: { kind: 'recovery' } });
  expect(patch).toHaveBeenCalledTimes(1);
  changes(event);
  doc.hidden = true;
  doc.dispatchEvent(new Event('visibilitychange'));
  expect(stop).toHaveBeenCalledTimes(2);
  vi.advanceTimersByTime(300_000);
  expect(refresh).toHaveBeenCalledTimes(1);
  doc.hidden = false;
  doc.dispatchEvent(new Event('visibilitychange'));
  expect(subscribe).toHaveBeenCalledTimes(4);
  expect(refresh).toHaveBeenCalledTimes(2);
  expect(recovery).toHaveBeenCalledTimes(1);
  await show(false);
  expect(stop).toHaveBeenCalledTimes(4);
  await show(true);
  await render(null);
  expect(stop).toHaveBeenCalledTimes(6);
  doc.dispatchEvent(new Event('visibilitychange'));
  vi.advanceTimersByTime(300_000);
  expect(refresh).toHaveBeenCalledTimes(2);
});

const response = (name: string) => ({
  total: 1,
  items: [{ id: 'ob', config: { name, password: 'private' } } as Outbound],
});
function useList(index: number) {
  const cache = useSessionSnapshots().outbounds;
  return useSnapshotPage(
    cache,
    '',
    { pageIndex: index, pageSize: 50, write: vi.fn() },
    listOutbounds,
  );
}
let list: ReturnType<typeof useList>;
function List({ index = 1 }: { index?: number }) {
  list = useList(index);
  return null;
}
it('paints only a display summary, revalidates and preserves it on failure', async () => {
  transport.mockResolvedValueOnce(response('first'));
  await render(<List />);
  expect(list.current?.items[0].config.password).toBe('private');
  await render(null);
  const next = pendingRead();
  transport.mockReturnValueOnce(next.promise);
  await render(<List />);
  expect(list.data?.items[0].config.name).toBe('first');
  expect(JSON.stringify(list.data)).not.toContain('private');
  expect(list.current).toBeUndefined();
  expect(list.invalidatedByWrite).toBe(false);
  expect(list.loading).toBe(true);
  await act(async () => next.reject(new Error('offline')));
  expect(list.error).toBe('offline');
  expect(list.data?.items[0].config.name).toBe('first');
  transport.mockResolvedValueOnce(response('new'));
  await act(async () => list.refresh());
  expect(list.current?.items[0].config.name).toBe('new');
});

it('identifies a write refresh only while replacing a live result in the same access scope', async () => {
  const next = pendingRead();
  transport.mockResolvedValueOnce(response('original')).mockReturnValueOnce(next.promise);
  vi.stubGlobal('fetch', async () => Response.json({}));
  await render(<List />);
  expect(list.invalidatedByWrite).toBe(false);
  await act(async () => {
    await apiRequest('/outbounds/ob', { method: 'PUT' });
  });
  expect(list.invalidatedByWrite).toBe(true);
  expect(list.current).toBeUndefined();
  expect(list.data?.items[0].config.name).toBe('original');
  await act(async () => next.reject(new ApiError('denied', 'http', 403)));
  expect(list.invalidatedByWrite).toBe(false);
  expect(list.data).toBeUndefined();
  expect(list.revoked).toBe(true);
});

it('keeps actions locked through retries after a failed refresh of a live result', async () => {
  transport.mockResolvedValueOnce(response('original')).mockRejectedValueOnce(new Error('offline'));
  await render(<List />);
  await act(async () => list.refresh());
  expect(list.current).toBeUndefined();
  const retry = pendingRead();
  transport.mockReturnValueOnce(retry.promise);
  await act(async () => list.refresh());
  expect(list.data?.items[0].config.name).toBe('original');
  expect(list.current).toBeUndefined();
  await act(async () => retry.resolve(response('verified')));
  expect(list.current?.items[0].config.name).toBe('verified');
});

const tags = { tagIds: ['t1', 't2'], tagMode: 'all' as const };
const untagged = { untagged: true };
let members: ReturnType<typeof useMemberList>;
function Members({
  enabled = true,
  tagged = true,
  pageSize = 50,
}: {
  enabled?: boolean;
  tagged?: boolean;
  pageSize?: number;
}) {
  members = useMemberList(enabled, ' Alex ', 'healthy', tagged ? tags : untagged, {
    pageIndex: 1,
    pageSize,
  });
  return null;
}
it('isolates member tags, pagination, role and session while refreshing trimmed searches over HTTP', async () => {
  const data = {
    items: [
      { id: 'member', username: 'Alex', email: 'private', subscription_quota: {}, relay_quota: {} },
    ],
    counts: { all: 3, healthy: 1 },
    total: 1,
  };
  const fetcher = vi
    .fn<(request: Request) => Promise<Response>>()
    .mockResolvedValueOnce(Response.json(data))
    .mockImplementation(
      (request) =>
        new Promise((_, reject) => {
          request.signal.addEventListener('abort', () => reject(request.signal.reason), {
            once: true,
          });
        }),
    );
  vi.stubGlobal('fetch', fetcher);
  await render(<Members />);
  const query = new URL(fetcher.mock.calls[0][0].url).searchParams;
  expect(Object.fromEntries(query)).toMatchObject({
    q: 'Alex',
    tags: 't1,t2',
    tag_mode: 'all',
    status: 'healthy',
    pageSize: '50',
  });
  expect(members.current?.items[0].email).toBe('private');
  await render(<Members tagged={false} />);
  expect(members.data).toBeUndefined();
  await render(<Members pageSize={25} />);
  expect(members.data).toBeUndefined();
  await render(<Members />);
  expect(members.data?.counts.healthy).toBe(1);
  expect(members.current).toBeUndefined();
  expect(JSON.stringify(members.data)).not.toContain('private');
  await render(<Members enabled={false} />);
  expect(members.data).toBeUndefined();
  expect(fetcher).toHaveBeenCalledTimes(4);
  await render(<Members />, 'other-admin');
  expect(members.data).toBeUndefined();
  expect(fetcher).toHaveBeenCalledTimes(5);
});

it('retires reads on page changes, writes, permission loss and unmount, even when the transport ignores cancellation', async () => {
  const old = pendingRead();
  const beforeSave = pendingRead();
  transport.mockReturnValueOnce(old.promise).mockReturnValueOnce(beforeSave.promise);
  await render(<List />);
  await render(<List index={2} />);
  expect(transport.mock.calls[0][2].signal?.aborted).toBe(true);
  expect(list.data).toBeUndefined();
  transport.mockResolvedValueOnce(response('after'));
  await act(async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => Response.json({})),
    );
    await apiRequest('/outbounds/ob', { method: 'PUT' });
  });
  expect(transport.mock.calls[1][2].signal?.aborted).toBe(true);
  await act(async () => {
    old.resolve(response('late'));
    beforeSave.resolve(response('obsolete'));
  });
  expect(list.data?.items[0].config.name).toBe('after');
  transport.mockRejectedValueOnce(new Error('unknown'));
  await render(<List />);
  expect(list.data).toBeUndefined();
  expect(list.loading).toBe(false);
  expect(list.error).toBe('unknown');
  transport.mockRejectedValueOnce(new ApiError('denied', 'http', 403));
  await render(<List index={2} />);
  expect(list.current).toBeUndefined();
  expect(list.data).toBeUndefined();
  expect(list.error).toBeTruthy();
  expect(transport).toHaveBeenCalledTimes(5);
  const pending = pendingRead();
  transport.mockReturnValueOnce(pending.promise);
  await act(async () => list.refresh());
  await render(null);
  await act(async () => pending.resolve(response('after exit')));
  transport.mockRejectedValueOnce(new Error('offline'));
  await render(<List index={2} />);
  expect(list.data).toBeUndefined();
});

const time = '2026-12-12T00:00:00Z';
const summary = {
  since: time,
  until: time,
  total: 1,
  succeeded: 1,
  failed: 0,
  active: 0,
  success_rate: 100,
};
const task = {
  id: 'task',
  node_id: 'node',
  node_name: 'Example',
  operation: 'node.inspect',
  operation_name: '检查节点',
  idempotency_key: 'private',
  state: 'succeeded',
  attempt: 1,
  max_attempts: 2,
  created_at: time,
  updated_at: time,
  deadline_at: time,
  error_code: '',
  result: { detail: 'private' },
};
let tasks: ReturnType<typeof useTasks>;
function Tasks({ q = 'first', range }: { q?: string; range?: TaskWindow }) {
  tasks = useTasks('all', 1, 50, { q }, range);
  return null;
}

it('keeps task windows relative across resubscriptions and separates cached pages', async () => {
  await render(<Tasks range="1h" />);
  const first = subscription().views.task_page;
  expect(first).toMatchObject({ range: '1h' });
  expect(first).not.toHaveProperty('since');
  await act(async () => frame('task_page', { items: [task], total: 1 }, first.generation));
  await render(<Tasks range="24h" />);
  expect(tasks.page).toBeNull();
  expect(subscription().views.task_page).toMatchObject({ range: '24h' });
  await render(<Tasks range="1h" />);
  expect(tasks.page?.total).toBe(1);
  await act(async () => frame('ready'));
  const next = subscription().views.task_page;
  expect(next.generation).not.toBe(first.generation);
  expect(next).toMatchObject({ range: '1h' });
  expect(next).not.toHaveProperty('since');
  await render(<Tasks />);
  expect(subscription().views.task_page).not.toHaveProperty('range');
});

it('reuses task rows and independent counts with updates off, drops old frames and pauses hidden views', async () => {
  await render(<Tasks />);
  const first = subscription();
  expect(first.enabled).toBe(false);
  const views = first.views;
  await act(async () => {
    frame('task_page', { items: [task], total: 1 }, views.task_page.generation);
    frame('task_summary', summary, views.task_summary.generation);
  });
  expect(tasks.page?.items[0].id).toBe(task.id);
  await render(<Tasks q="second" />);
  expect(tasks.page).toBeNull();
  expect(tasks.summary?.total).toBe(1);
  expect(subscription().views.task_summary).toEqual(views.task_summary);
  await act(async () => frame('task_page', { items: [], total: 0 }, views.task_page.generation));
  expect(tasks.page).toBeNull();
  await render(null);
  expect(subscription().views).toEqual({});
  await render(<Tasks />);
  expect(tasks.page?.items[0].id).toBe(task.id);
  expect(JSON.stringify(tasks.page)).not.toContain('private');
  expect(tasks.summary).toEqual(summary);
  const generation = subscription().views.task_page.generation;
  await act(async () => frame('task_page_error', { message: 'reload failed' }, generation));
  expect(tasks.page?.total).toBe(1);
  expect(tasks.pageFailed).toBe(true);
  expect(report).toHaveBeenCalledWith('reload failed');
  await act(async () => {
    doc.hidden = true;
    doc.dispatchEvent(new Event('visibilitychange'));
  });
  expect(subscription().views).toEqual({});
  await act(async () => {
    doc.hidden = false;
    doc.dispatchEvent(new Event('visibilitychange'));
  });
  expect(subscription().views.task_page.generation).not.toBe(generation);
  const old = subscription().views;
  await act(async () => {
    frame('ready');
    frame('ready');
  });
  expect(tasks.page).toBeNull();
  expect(tasks.summary).toBeNull();
  expect(subscription().views.task_page.generation).not.toBe(old.task_page.generation);
  await act(async () => frame('task_page', { items: [task], total: 1 }, old.task_page.generation));
  expect(tasks.page).toBeNull();
  await act(async () =>
    frame('task_page', { items: [], total: 0 }, subscription().views.task_page.generation),
  );
  expect(tasks.page?.total).toBe(0);
});

let home: ReturnType<typeof useOverview>;
function Home({ range }: { range: 'week' | 'day' }) {
  home = useOverview(range);
  return null;
}
it('keys both overview streams by range and zone, unsubscribes on exit and keeps errors independent', async () => {
  await render(<Home range="week" />);
  const week = subscription().overview;
  const stats = { nodes: 4, tasks: summary, attention: [], token: 'private' };
  const traffic = { points: [], timezone: week.timezone, rx_bytes: null, tx_bytes: '15' };
  await act(async () => {
    frame('overview', stats, week.generation);
    frame('overview_traffic', traffic, week.traffic_generation);
  });
  await render(<Home range="day" />);
  expect(home.traffic).toBeUndefined();
  expect(home.overview).toBeUndefined();
  const day = subscription().overview;
  await act(async () => {
    frame('overview', stats, week.generation);
    frame('overview_traffic', traffic, week.traffic_generation);
    frame('overview_traffic', { ...traffic, timezone: 'other' }, day.traffic_generation);
  });
  expect(home.traffic).toBeUndefined();
  expect(home.overview).toBeUndefined();
  await render(null);
  expect(subscription().overview).toBeUndefined();
  await render(<Home range="week" />);
  expect(home.traffic).toEqual(traffic);
  expect(home.overview?.nodes).toBe(4);
  expect(home.overview).not.toHaveProperty('token');
  const next = subscription().overview;
  await act(async () => {
    frame('overview_error', {}, next.generation);
    frame('overview_traffic', { ...traffic, rx_bytes: '10' }, next.traffic_generation);
  });
  expect(home.overview?.nodes).toBe(4);
  expect(home.traffic?.rx_bytes).toBe('10');
  expect(report).toHaveBeenCalledWith(expect.stringContaining('总览统计'));
  await act(async () => frame('closed'));
  expect(home.overview).toBeUndefined();
  expect(home.traffic).toBeUndefined();
  expect(subscription().overview).toBeUndefined();
});
