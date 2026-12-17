import { afterEach, expect, it, vi } from 'vitest';
import { browserOperation } from './browser-operations';
import { installApiTransport } from './client';
import { deleteRelay, getRelay, listRelays, type RelaySummary, submitRelay } from './relays';

afterEach(() => vi.unstubAllGlobals());

it('withdraws and deletes using the listed draft version and session CSRF token', async () => {
  vi.stubGlobal('location', { origin: 'http://localhost' });
  const requests: unknown[] = [];
  vi.stubGlobal('fetch', async (request: Request) => {
    requests.push([
      request.method,
      new URL(request.url).pathname,
      request.headers.get('X-CSRF-Token'),
      await request.json(),
    ]);
    return request.method === 'DELETE'
      ? new Response(null, { status: 204 })
      : Response.json({ id: 'task' }, { status: 202 });
  });
  const route = { id: 'entry', draft: { version: 3 }, target_revision: 9 } as RelaySummary;
  const session = {
    user: { id: 'user', username: 'test', role: 'operator' as const },
    csrf_token: 'test-csrf',
    expires_at: '',
  };
  await submitRelay(route, 'withdraw', 'retry-key', session);
  expect(requests).toEqual([
    [
      'POST',
      '/api/v1/relays/entry/withdraw',
      'test-csrf',
      { version: 3, request_key: 'retry-key' },
    ],
  ]);
  await deleteRelay({ ...route, removed_at: '2026-12-17T06:01:00Z' }, session);
  expect(requests[1]).toEqual(['DELETE', '/api/v1/relays/entry', 'test-csrf', { version: 3 }]);
});

it('requests successive numbered pages', async () => {
  vi.stubGlobal('location', { origin: 'http://localhost' });
  const pages: (string | null)[] = [];
  vi.stubGlobal('fetch', async (request: Request) => {
    pages.push(new URL(request.url).searchParams.get('pageIndex'));
    return Response.json({ items: [], total: 51 });
  });
  const signal = new AbortController().signal;
  await listRelays({ pageIndex: 1, pageSize: 50 }, signal);
  await listRelays({ pageIndex: 2, pageSize: 50 }, signal);
  expect(pages).toEqual(['1', '2']);
});

it('keeps the filtered summary page, off-page diagnostics and engine review separate', async () => {
  const calls: unknown[] = [];
  const uninstall = installApiTransport(async (method, params) => {
    calls.push([method, params.id, params.query]);
    return { items: [], total: 1000 };
  });
  try {
    const signal = new AbortController().signal;
    await listRelays(
      {
        pageIndex: 2,
        pageSize: 50,
        sort: 'name',
        landing: 'sing/two',
        status: 'available',
        entry_node: 'entry',
        q: '上海',
      },
      signal,
    );
    expect(calls).toEqual([
      [
        'listRelays',
        undefined,
        {
          pageIndex: '2',
          pageSize: '50',
          sort: 'name',
          landing: 'sing/two',
          status: 'available',
          entry_node: 'entry',
          q: '上海',
        },
      ],
    ]);
    await getRelay('off-page', signal);
    expect(calls[1]).toEqual(['getRelay', 'off-page', {}]);
    expect(browserOperation('GET', '/engines/sing/relay-impacts')).toMatchObject({
      method: 'getRelayImpacts',
      id: 'sing',
    });
    expect(browserOperation('POST', '/relays/off-page/publish')).toBeUndefined();
  } finally {
    uninstall();
  }
});
