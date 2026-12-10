import { expect, it } from 'vitest';
import { cursorForPage, firstCursor, hasUnknownPage, pageWithLookahead } from './cursor-page';
import { restoreCursor } from './use-url-cursor';

it('uses returned cursors to go forward one page and jump back to a known page', () => {
  const second = cursorForPage(firstCursor, 2, 'c10');
  const third = cursorForPage(second, 3, 'c20');
  expect(third).toEqual({ after: 'c20', history: ['', 'c10'] });
  expect(cursorForPage(third, 2, 'c30')).toEqual(second);
  expect(cursorForPage(third, 1, 'c30')).toEqual(firstCursor);
  expect(cursorForPage(third, 5, 'c30')).toBe(third);
  expect(cursorForPage(third, 4, '')).toBe(third);
});

it('disables forward navigation on an exactly full last page and reuses the lookahead row', () => {
  const items = [{ id: 'a' }, { id: 'b' }, { id: 'c' }];
  expect(pageWithLookahead(items, 3)).toEqual({ items, nextCursor: '' });
  expect(pageWithLookahead(items, 2)).toEqual({ items: items.slice(0, 2), nextCursor: 'b' });
  expect(pageWithLookahead([], 2)).toEqual({ items: [], nextCursor: '' });
});

it('restores visited cursors only when the URL cursor and page size match', () => {
  const saved = { after: 'c20', pageSize: 10, history: ['', 'c10'] };
  const restored = restoreCursor('c20', 10, saved);
  expect(hasUnknownPage(restored)).toBe(false);
  expect(cursorForPage(restored, 2, '')).toEqual({ after: 'c10', history: [''] });
  for (const cursor of [
    restoreCursor('c20', 20, saved),
    restoreCursor('else', 10, saved),
    restoreCursor('c20', 10),
  ]) {
    expect(hasUnknownPage(cursor)).toBe(true);
    const next = cursorForPage(cursor, 2, 'c30');
    expect(hasUnknownPage(next)).toBe(true);
    expect(cursorForPage(next, 1, '')).toEqual(cursor);
  }
  expect(restoreCursor('', 10, saved)).toBe(firstCursor);
});
