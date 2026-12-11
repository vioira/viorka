import { afterEach, expect, it, vi } from 'vitest';
import { listRelays } from './relays';

afterEach(() => vi.unstubAllGlobals());

it('requests successive numbered pages', async () => {
  vi.stubGlobal('location', { origin: 'http://localhost' });
  const pages: (string | null)[] = [];
  vi.stubGlobal('fetch', async (request: Request) => {
    pages.push(new URL(request.url).searchParams.get('pageIndex'));
    return Response.json({ items: [], total: 51 });
  });
  const signal = new AbortController().signal;
  await listRelays(undefined, undefined, 1, signal);
  await listRelays(undefined, undefined, 2, signal);
  expect(pages).toEqual(['1', '2']);
});
