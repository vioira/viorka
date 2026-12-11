import { afterEach, expect, it, vi } from 'vitest';
import type { Session } from '@/api/auth';
import {
  clearRecentVisits,
  getRecentVisits,
  recentVisitOwner,
  recordRecentVisit,
} from './recent-visits';

const session: Session = {
  user: { id: 'a', role: 'admin', username: 'a' },
  expires_at: '2030-01-01',
  csrf_token: 'private',
};
afterEach(() => {
  clearRecentVisits();
  vi.unstubAllGlobals();
});

it('isolates command history by login, account and role and clears it at logout', () => {
  const data = new Map<string, string>();
  vi.stubGlobal('sessionStorage', {
    getItem: (k: string) => data.get(k),
    setItem: (k: string, value: string) => data.set(k, value),
    removeItem: (k: string) => data.delete(k),
  });
  const owner = recentVisitOwner(session);
  const visit = { path: '/nodes/a', label: 'Node A' };
  recordRecentVisit(owner, 'admin', visit);
  expect(getRecentVisits(owner, 'admin')).toEqual([visit]);
  expect([...data.values()].join('')).not.toContain(session.csrf_token);
  for (const other of [
    { ...session, user: { ...session.user, id: 'b' } },
    { ...session, user: { ...session.user, role: 'viewer' as const } },
    { ...session, expires_at: '2030-01-02' },
  ])
    expect(getRecentVisits(recentVisitOwner(other), other.user.role)).toEqual([]);
  clearRecentVisits();
  expect(getRecentVisits(owner, 'admin')).toEqual([]);
});

it('retains the five most recent distinct destinations when storage is unavailable', () => {
  for (let n = 1; n <= 6; n++)
    recordRecentVisit('a', 'admin', { path: `/nodes/${n}`, label: String(n) });
  const revisit = { path: '/nodes/4?tab=metrics', label: 'four' };
  recordRecentVisit('a', 'admin', revisit);
  expect(getRecentVisits('a', 'admin')[0]).toEqual(revisit);
  expect(getRecentVisits('a', 'admin').map((v) => v.label)).toEqual(['four', '6', '5', '3', '2']);
  expect(getRecentVisits('b', 'admin')).toEqual([]);
});

it('collapses stored filter variants to the newest visit while preserving distinct pages', () => {
  const audit = { path: '/operations/audit-logs?kind=login', label: '审计日志' };
  const tasks = { path: '/operations/tasks?status=failed', label: '任务中心' };
  const nodes = ['a', 'b'].map((id) => ({ path: `/nodes/${id}`, label: '节点' }));
  vi.stubGlobal('sessionStorage', {
    getItem: () =>
      JSON.stringify({
        owner: 'a',
        items: [audit, tasks, { ...audit, path: '/operations/audit-logs/' }, ...nodes],
      }),
    removeItem: () => {},
  });
  expect(getRecentVisits('a', 'admin')).toEqual([audit, tasks, ...nodes]);
});

it('filters visits against current route permissions on read', () => {
  recordRecentVisit('owner', 'admin', { path: '/operations/audit-logs?q=test', label: '审计' });
  recordRecentVisit('owner', 'admin', { path: '/nodes/1?tab=ports', label: '端口池' });
  recordRecentVisit('owner', 'admin', { path: '/subscriptions/recovery', label: '恢复核对' });
  recordRecentVisit('owner', 'admin', { path: '/subscriptions/rules', label: '分发规则' });
  expect(getRecentVisits('owner', 'operator').map((item) => item.label)).toEqual([
    '分发规则',
    '恢复核对',
  ]);
  expect(getRecentVisits('owner', 'viewer').map((item) => item.label)).toEqual(['分发规则']);
});
