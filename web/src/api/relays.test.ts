import { afterEach, expect, it, vi } from 'vitest';
import { listRelays } from './relays';

afterEach(() => vi.unstubAllGlobals());

it('omits the empty first-page cursor and sends the returned cursor for the next page', async () => {
  vi.stubGlobal('location', { origin: 'http://localhost' });
  const cursors: (string | null)[] = [];
  vi.stubGlobal('fetch', async (request: Request) => {
    cursors.push(new URL(request.url).searchParams.get('after'));
    return Response.json({ items: [], next_cursor: 'relay-50' });
  });
  const signal = new AbortController().signal;
  const page = await listRelays(undefined, undefined, '', signal);
  await listRelays(undefined, undefined, page.next_cursor, signal);
  expect(cursors).toEqual([null, 'relay-50']);
});
