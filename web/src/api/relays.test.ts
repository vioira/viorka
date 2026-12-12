import { afterEach, expect, it, vi } from 'vitest';
import { browserOperation } from './browser-operations';
import { installApiTransport } from './client';
import { getRelay, listRelays } from './relays';

afterEach(() => vi.unstubAllGlobals());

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
