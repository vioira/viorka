import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import type { Session } from './auth';
import { installApiTransport } from './client';
import {
  getTask,
  getTaskSummary,
  inspectTaskEngine,
  listTasks,
  parseTask,
  taskFilters,
} from './tasks';

const task = {
  id: 'task-1',
  node_id: 'node-1',
  node_name: 'Hong Kong',
  operation: 'node.inspect',
  operation_name: '检查节点',
  idempotency_key: 'key-1',
  state: 'queued',
  attempt: 0,
  max_attempts: 3,
  created_at: '2026-10-31T00:00:00Z',
  updated_at: '2026-10-31T00:00:00Z',
  deadline_at: '2026-10-31T00:05:00Z',
  result: null,
  error_code: '',
};
const summary = {
  since: '2026-10-30T00:00:00Z',
  until: '2026-10-31T00:00:00Z',
  total: 4,
  succeeded: 2,
  failed: 1,
  active: 1,
  success_rate: 200 / 3,
};
beforeEach(() => vi.stubGlobal('location', { origin: 'http://localhost' }));
afterEach(() => vi.unstubAllGlobals());
it('offers all server task states, including the canonical cancellation spelling', () => {
  expect(taskFilters.map(({ value }) => value)).toEqual([
    'all',
    'queued',
    'dispatched',
    'accepted',
    'running',
    'succeeded',
    'failed',
    'cancelled',
    'rolled_back',
  ]);
});
it('accepts missing milestones but rejects invalid, duplicated and out-of-order events', () => {
  const accepted = { state: 'accepted', attempt: 1, recorded_at: task.created_at };
  const dispatched = { ...accepted, state: 'dispatched' };
  const detail = { ...task, attempt: 1, state: 'accepted' };
  expect(parseTask({ ...detail, attempt_events: [accepted] }).attempt_events).toEqual([accepted]);
  for (const attempt_events of [
    null,
    [accepted, accepted],
    [accepted, dispatched],
    [{ ...accepted, attempt: 2 }],
    [{ ...accepted, state: 'succeeded' }],
    [{ ...accepted, recorded_at: 'bad' }],
  ]) {
    expect(() => parseTask({ ...detail, attempt_events })).toThrow();
  }
  expect(() => parseTask({ ...detail, inspect_engine_id: 'sing' })).toThrow();
});
it('only requests a separate state inspection for the bound engine', async () => {
  const failed = parseTask({
    ...task,
    operation: 'engine.stop',
    state: 'failed',
    error_code: 'engine_result_unknown',
    attempt: 1,
    inspect_engine_id: 'sing',
    result: { resource_id: 'other' },
  });
  const session = { user: { role: 'operator' } } as Session;
  const created = { ...task, id: 'check', idempotency_key: 'new-key', operation: 'engine.inspect' };
  const call = vi.fn(async () => created);
  const uninstall = installApiTransport(call);
  try {
    await expect(
      inspectTaskEngine(failed, { user: { role: 'viewer' } } as Session, 'new-key'),
    ).rejects.toThrow();
    await expect(
      inspectTaskEngine({ ...failed, inspect_engine_id: undefined }, session, 'new-key'),
    ).rejects.toThrow();
    expect(call).not.toHaveBeenCalled();
    expect((await inspectTaskEngine(failed, session, 'new-key')).id).toBe('check');
    expect(call).toHaveBeenCalledWith(
      'engineAction',
      {
        id: 'sing',
        query: {},
        body: { operation: 'engine.inspect', idempotency_key: 'new-key', confirm: true },
      },
      expect.anything(),
    );
    call.mockResolvedValueOnce({ ...created, node_id: 'other' });
    await expect(inspectTaskEngine(failed, session, 'new-key')).rejects.toThrow();
  } finally {
    uninstall();
  }
});
it('reads summary over HTTP while task details use the installed socket transport', async () => {
  const uninstall = installApiTransport(async (method, params) => {
    if (method === 'getTask' && params.id === task.id) return task;
    throw new Error('资源不存在');
  });
  vi.stubGlobal('fetch', async (request: Request) => {
    expect(new URL(request.url).pathname).toBe('/api/v1/tasks/summary');
    return Response.json(summary);
  });
  try {
    expect(await getTaskSummary()).toEqual(summary);
    expect(await getTask(task.id)).toEqual(task);
  } finally {
    uninstall();
  }
});
it('requests the server filter and page index without aggregating node pages', async () => {
  let url: URL | undefined;
  vi.stubGlobal('fetch', async (request: Request) => {
    url = new URL(request.url);
    return Response.json({ items: [task], total: 1 });
  });
  expect((await listTasks('queued', 2)).items).toEqual([task]);
  expect(url?.pathname).toBe('/api/v1/tasks');
  expect(Object.fromEntries(url?.searchParams ?? [])).toEqual({
    state: 'queued',
    pageIndex: '2',
    pageSize: '50',
  });
});
it('rejects a detail response for a different task', async () => {
  vi.stubGlobal('fetch', async () => Response.json(task));
  expect(await getTask(task.id)).toEqual(task);
  await expect(getTask('other')).rejects.toMatchObject({ kind: 'invalid-response' });
});
it.each([
  null,
  {},
  { items: [{ ...task, operation_name: '' }], total: 1 },
  { items: [{ ...task, operation_name: undefined }], total: 1 },
  { items: [null], total: 1 },
  { items: [{ ...task, created_at: 'bad' }], total: 1 },
  { items: [task, task], total: 1 },
  { items: [task], total: -1 },
])('rejects malformed task pages', async (value) => {
  vi.stubGlobal('fetch', async () => Response.json(value));
  await expect(listTasks()).rejects.toMatchObject({ kind: 'invalid-response' });
});
it('preserves a missing success rate instead of claiming zero percent', async () => {
  vi.stubGlobal('fetch', async () =>
    Response.json({ ...summary, total: 0, succeeded: 0, failed: 0, active: 0, success_rate: null }),
  );
  expect((await getTaskSummary()).success_rate).toBeNull();
  vi.stubGlobal('fetch', async () => Response.json(summary));
  expect((await getTaskSummary()).success_rate).toBe(summary.success_rate);
});
it.each([
  { ...summary, success_rate: 101 },
  { ...summary, failed: -1 },
  { ...summary, total: 1 },
  { ...summary, since: 'bad' },
  { ...summary, success_rate: null },
])('rejects malformed summary', async (value) => {
  vi.stubGlobal('fetch', async () => Response.json(value));
  await expect(getTaskSummary()).rejects.toMatchObject({ kind: 'invalid-response' });
});
it('preserves cancellation and reports authorization failures', async () => {
  const controller = new AbortController();
  controller.abort();
  await expect(listTasks('all', 1, controller.signal)).rejects.toBe(controller.signal.reason);
  vi.stubGlobal('fetch', async () => Response.json({ code: 'unauthorized' }, { status: 401 }));
  await expect(listTasks()).rejects.toMatchObject({ status: 401 });
});
