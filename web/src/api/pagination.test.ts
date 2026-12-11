import { expect, it, vi } from 'vitest';
import { readAllPages } from './pagination';

it('stops at the original last page if the list grows during a read', async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce({ items: ['a', 'b'], total: 3 })
    .mockResolvedValueOnce({ items: ['b', 'c'], total: 5 });
  await expect(readAllPages(2, fetch, (item: string) => item)).resolves.toEqual(['a', 'b', 'c']);
  expect(fetch.mock.calls).toEqual([
    [1, 2],
    [2, 2],
  ]);
});

it('stops on an empty page after rows are deleted', async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce({ items: ['a'], total: 3 })
    .mockResolvedValueOnce({ items: [], total: 1 });
  await expect(readAllPages(1, fetch, (item: string) => item)).resolves.toEqual(['a']);
  expect(fetch).toHaveBeenCalledTimes(2);
});

it('reports a repeated page instead of returning a partial selection', async () => {
  const fetch = vi.fn().mockResolvedValue({ items: ['a'], total: 2 });
  await expect(readAllPages(1, fetch, (item: string) => item)).rejects.toMatchObject({
    kind: 'invalid-response',
  });
});
