import { afterEach, expect, it, vi } from 'vitest';
import { BrowserSocket } from '@/api/browser-socket';
import { apiRequest, installApiTransport } from '@/api/client';
import { getMemberGrantLink, type MemberList } from '@/api/members';
import type { Overview, OverviewTraffic } from '@/api/overview';
import type { ProtocolPreset } from '@/api/protocol-presets';
import type { listProxyServices } from '@/api/proxy-services';
import type { RelayList } from '@/api/relays';
import type { TaskSummary } from '@/api/tasks';
import { DisplayCache, SessionSnapshots } from './session-snapshots';

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const empty = { total: 0, items: [] };
function seed(session: SessionSnapshots, key = 'test') {
  session.nodes.saveList([], session.nodes.version);
  session.overview.save(
    key,
    { nodes: 3, attention: [], tasks: {} } as unknown as Overview,
    session.overview.version(),
  );
  session.traffic.save(
    key,
    { points: [] } as unknown as OverviewTraffic,
    session.traffic.version(),
  );
  session.tasks.save(key, empty, session.tasks.version());
  session.summary.save(key, { total: 0 } as TaskSummary, session.summary.version());
  session.audit.save(key, empty, session.audit.version());
  session.services.save(
    key,
    {
      ...empty,
      nodes: [],
      counts: { all: 0, running: 0, pending: 0, attention: 0 },
      restricted: false,
      managed_relay_count: 0,
    },
    session.services.version(),
  );
  session.relays.save(
    key,
    {
      ...empty,
      entries: [],
      landings: [],
      counts: { all: 0, available: 0, pending: 0, attention: 0 },
    },
    session.relays.version(),
  );
  session.presets.save(key, empty, session.presets.version());
  session.outbounds.save(key, empty, session.outbounds.version());
  session.members.save(
    key,
    { ...empty, counts: { all: 0, healthy: 0, quota: 0, attention: 0, inactive: 0 } },
    session.members.version(),
  );
}
function visible(s: SessionSnapshots, key = 'test') {
  return (
    [
      'tasks',
      'summary',
      'services',
      'relays',
      'members',
      'overview',
      'traffic',
      'audit',
      'presets',
      'outbounds',
    ] as const
  ).filter((name) => !!s[name].read(key));
}

it('preserves session snapshots during a read-only alert sampling check', () => {
  const s = new SessionSnapshots();
  seed(s);
  const before = visible(s);
  s.afterWrite('/settings/notifications/sampling');
  expect(visible(s)).toEqual(before);
  expect(s.nodes.list()).toBeDefined();
});

it('keeps the live service and member views mounted when exporting a grant link', async () => {
  vi.stubGlobal('location', { origin: 'http://127.0.0.1' });
  const link = { url: 'vless://test@example.net:443' };
  vi.stubGlobal('fetch', async () => Response.json(link));
  const session = {
    user: { id: 'admin', username: 'admin', role: 'admin' as const },
    csrf_token: 'csrf',
    expires_at: '2030-01-01T00:00:00Z',
  };
  const s = new SessionSnapshots();
  const stop = s.listen(new BrowserSocket(session.csrf_token));
  try {
    seed(s);
    const before = visible(s);
    const version = s.services.version();
    const result = await getMemberGrantLink(
      session,
      'alice',
      'engine',
      'service',
      new AbortController().signal,
    );
    expect(result).toEqual(link);
    expect(s.services.version()).toBe(version);
    expect(visible(s)).toEqual(before.filter((name) => name !== 'audit'));
  } finally {
    stop();
  }
});

it.each([
  '/members/alice/grants',
  '/members/alice/grants/engine/service/rotate',
  '/members/alice/grants/engine/connection',
  '/members/alice/grants/engine/connections',
  '/members/alice/grants/engine/preview',
])('still invalidates service and member views for a grant change at %s', (path) => {
  const s = new SessionSnapshots();
  seed(s);
  s.afterWrite(path);
  expect(s.services.read('test')).toBeUndefined();
  expect(s.members.read('test')).toBeUndefined();
  expect(s.audit.read('test')).toBeUndefined();
});

it('evicts older keys across every console summary when navigating many filters', () => {
  const s = new SessionSnapshots();
  const keys = Array.from({ length: 100 }, (_, i) => `filter-${i}`);
  for (const key of keys) seed(s, key);
  const retained = keys.flatMap((key) => visible(s, key));
  expect(retained).toHaveLength(62);
  expect(visible(s, keys[91])).toEqual([]);
  expect(visible(s, keys[92])).toEqual(['tasks', 'services', 'relays', 'members', 'audit']);
  expect(visible(s, keys[99])).toHaveLength(10);
  seed(s, 'x'.repeat(2049));
  expect(visible(s, 'x'.repeat(2049))).toEqual([]);
});

it('bounds all projections, promotes on read and never renews a TTL on a hit', () => {
  vi.useFakeTimers();
  const cache = new DisplayCache(2, 100, (value: string) => ({ value }));
  cache.save('a', 'a', 0);
  cache.save('b', 'b', 0);
  const a = cache.read('a');
  if (a) a.value = 'mutated';
  cache.save('c', 'c', 0);
  expect(cache.read('b')).toBeUndefined();
  expect(cache.read('a')?.value).toBe('a');
  cache.save('a', 'x'.repeat(262145), 0);
  expect(cache.read('a')).toBeUndefined();
  const s = new SessionSnapshots();
  seed(s);
  expect(visible(s)).toHaveLength(10);
  expect(visible(new SessionSnapshots())).toEqual([]);
  vi.advanceTimersByTime(14999);
  expect(visible(s)).toHaveLength(10);
  vi.advanceTimersByTime(1);
  expect(visible(s)).toEqual([
    'services',
    'relays',
    'members',
    'overview',
    'traffic',
    'audit',
    'presets',
    'outbounds',
  ]);
  vi.advanceTimersByTime(15000);
  expect(visible(s)).toEqual(['audit', 'presets', 'outbounds']);
  vi.advanceTimersByTime(30000);
  expect(visible(s)).toEqual(['presets', 'outbounds']);
  vi.advanceTimersByTime(240000);
  expect(visible(s)).toEqual([]);
});

it('excludes nested secrets, contact data, raw responses, direct links and authority from snapshots', () => {
  const s = new SessionSnapshots();
  const extra = { token: 'secret', password: 'secret', url: 'secret', can_manage: true };
  const quota = { used_bytes: 1, ...extra };
  s.members.save(
    'k',
    {
      total: 1,
      counts: { ...extra },
      items: [
        {
          ...extra,
          id: 'u',
          username: 'User',
          email: 'secret',
          subscription_id: 'secret',
          subscription_quota: quota,
          relay_quota: quota,
          tags: [{ name: 'Tag', ...extra }],
          last_access: { at: 'today', ...extra },
        },
      ],
    } as unknown as MemberList,
    0,
  );
  s.presets.save(
    'k',
    {
      total: 1,
      items: [
        {
          id: 'p',
          config: { name: 'Preset', path: 'secret', short_ids: ['secret'], ...extra },
          reference_issues: { xray: 'secret' },
        } as unknown as ProtocolPreset,
      ],
    },
    0,
  );
  s.services.save(
    'k',
    {
      total: 1,
      counts: {},
      nodes: [extra],
      selected: extra,
      items: [
        {
          ...extra,
          node: extra,
          engine: extra,
          service: { ...extra, name: 'Proxy', target_host: 'secret' },
          relay_summary: extra,
        },
      ],
    } as unknown as Awaited<ReturnType<typeof listProxyServices>>,
    0,
  );
  s.relays.save(
    'k',
    {
      total: 1,
      counts: {},
      entries: [],
      landings: [],
      items: [
        {
          ...extra,
          draft: { name: 'Relay', public: extra, listen: extra, dial: extra },
          can_publish: true,
        },
      ],
    } as unknown as RelayList,
    0,
  );
  const encoded = JSON.stringify(
    [s.services, s.relays, s.members, s.presets].map((cache) => cache.read('k')),
  );
  expect(encoded).not.toMatch(/secret|can_manage":true|can_publish/);
  for (const value of ['Proxy', 'Relay', 'User', 'Tag', 'Preset', 'shortIdCount'])
    expect(encoded).toContain(value);
});

it.each([
  '/auth/logout',
  '/auth/logout-all',
  '/users/u/role',
  '/users/u/engine-access/n',
  '/nodes/n/engine-access',
  '/backups/restore',
])('discards every projection and fences pending requests after %s', (path) => {
  const s = new SessionSnapshots();
  seed(s);
  const version = s.outbounds.version();
  s.afterWrite(path);
  s.outbounds.save('test', empty, version);
  expect(visible(s)).toEqual([]);
  expect(s.nodes.list()).toBeUndefined();
});

it('invalidates on HTTP denials and successful WS mutations but ignores a disposed session', async () => {
  vi.stubGlobal('location', { origin: 'http://127.0.0.1' });
  const socket = new BrowserSocket('test');
  const s = new SessionSnapshots();
  const stop = s.listen(socket);
  const next = new SessionSnapshots();
  let stopNext: (() => void) | undefined;
  const uninstall = installApiTransport(vi.fn().mockResolvedValueOnce({}));
  try {
    seed(s);
    await apiRequest('/protocol-presets/p', { method: 'DELETE', responseType: 'void' });
    expect(visible(s)).toEqual(['outbounds']);
    seed(s);
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => Response.json({}, { status: 401 })),
    );
    await expect(apiRequest('/auth/session')).rejects.toMatchObject({ status: 401 });
    expect(visible(s)).toEqual([]);
    expect(s.nodes.list()).toBeUndefined();
    const denied = expect(apiRequest('/members')).rejects.toMatchObject({ status: 401 });
    stop();
    stopNext = next.listen(socket);
    seed(next);
    await denied;
    expect(visible(next)).toHaveLength(10);
  } finally {
    stop();
    stopNext?.();
    uninstall();
  }
});
