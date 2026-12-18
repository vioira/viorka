import { expect, it } from 'vitest';
import { listReturnTarget } from '@/hooks/use-list-return';
import { contentTransition } from '@/layouts/use-content-transition';
import { restorationKey } from './scroll';

it('公开首页保留原始查询串，显式返回和浏览器后退分别使用对应的列表条目', () => {
  const origin = { pathname: '/', search: '?group=A&q=Tokyo%20Edge&view=table', key: 'first' };
  const back = listReturnTarget(origin, '/');
  expect(back.to).toBe('/?group=A&q=Tokyo%20Edge&view=table');
  const location = { ...origin, key: 'second', state: back.state, hash: '' };
  expect(restorationKey(location, false)).toBe('first');
  expect(restorationKey(location, true)).toBe('second');
  expect(restorationKey({ ...location, search: '?group=B' }, false)).toBeUndefined();
  for (const pathname of ['//', '//other.example', '/nodes', '']) {
    expect(listReturnTarget({ ...origin, pathname }, '/')).toEqual({ to: '/', state: null });
  }
  expect(listReturnTarget({ ...origin, search: '//other.example' }, '/')).toEqual({
    to: '/',
    state: null,
  });
});

it('returns to the exact list entry and uses the current history key on POP', () => {
  const origin = {
    pathname: '/nodes',
    search: '?view=table&q=HK&pageSize=10&pageIndex=2',
    key: 'from',
  };
  const target = listReturnTarget(origin, '/nodes');
  expect(target.to).toBe(origin.pathname + origin.search);
  const location = { ...origin, key: 'current', hash: '', state: target.state };
  expect(restorationKey(location, false)).toBe('from');
  expect(restorationKey(location, true)).toBe('current');
  expect(restorationKey({ ...location, search: '' }, false)).toBeUndefined();
  expect(restorationKey({ ...location, state: null }, false)).toBeUndefined();
  for (const invalid of [
    { ...origin, pathname: '//bad.example' },
    { ...origin, search: '//other' },
  ]) {
    expect(listReturnTarget(invalid, '/nodes')).toEqual({ to: '/nodes', state: null });
  }
});

it('only moves between the inventory and details and does not animate tab routes', () => {
  expect(contentTransition('/nodes', '/nodes/n')).toBe(6);
  expect(contentTransition('/nodes/n', '/nodes')).toBe(-6);
  expect(contentTransition('/nodes', '/nodes/public-status')).toBe(0);
  expect(contentTransition('/nodes', '/overview')).toBe(0);
  expect(contentTransition('/proxy/outbounds', '/proxy/outbounds/new')).toBe(0);
  for (const [from, to] of [
    ['/nodes/n', '/nodes/n'],
    ['/proxy/services', '/proxy/relays'],
    ['/subscriptions', '/subscriptions/rules'],
    ['/operations/tasks', '/operations/audit-logs'],
  ]) {
    expect(contentTransition(from, to)).toBeUndefined();
  }
});
