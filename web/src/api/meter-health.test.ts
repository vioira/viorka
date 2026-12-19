import { expect, it } from 'vitest';
import { browserOperation } from './browser-operations';
import { type MeterHealthPage, parseMeterHealth } from './meter-health';

const page: MeterHealthPage = {
  checked_at: '2026-12-12T08:08:00Z',
  next_change_at: '2026-12-12T08:10:00Z',
  expiring: 1,
  expired: 0,
  affected_users: 0,
  affected_lines: 0,
  total: 2,
  items: [
    {
      user_id: 'a',
      username: 'alice',
      engine_id: 'sing',
      engine: 'sing-box',
      kind: 'subscription',
      service_id: 'landing',
      required: true,
      state: 'expiring',
      sampled_at: '2026-12-12T08:00:00Z',
      expires_at: '2026-12-12T08:10:00Z',
      used_bytes: '9007199254740993',
    },
    {
      user_id: 'b',
      username: 'bob',
      engine_id: 'realm',
      engine: 'realm',
      kind: 'relay',
      service_id: 'entry',
      required: false,
      state: 'waiting',
      used_bytes: '0',
    },
  ],
};

it('reads only declared meter snapshots and preserves missing baselines', () => {
  expect(browserOperation('GET', '/nodes/my-node/meter-health')).toEqual({
    method: 'getNodeMeterHealth',
    id: 'my-node',
  });
  expect(browserOperation('POST', '/nodes/my-node/meter-health')).toBeUndefined();
  const result = parseMeterHealth(page);
  expect(result.items[0].used_bytes).toBe('9007199254740993');
  expect(result.items[1].sampled_at).toBeUndefined();
});

it('rejects malformed states, counters and dates', () => {
  for (const override of [
    { sampled_at: undefined },
    { expires_at: 'bad' },
    { used_bytes: -1 },
    { state: 'error' },
    { reason: 'unsanitized text' },
  ]) {
    const items = [{ ...page.items[0], ...override }] as MeterHealthPage['items'];
    expect(() => parseMeterHealth({ ...page, items })).toThrow('计量状态响应无效');
  }
  expect(() => parseMeterHealth({ ...page, affected_users: 3 })).toThrow('计量状态响应无效');
});

it('counts users without an initial reading, even before any samples expire', () => {
  for (const reason of ['permission_denied', 'unsupported', 'table_error'] as const) {
    const error = { ...page.items[1], required: true, state: 'error' as const, reason };
    const result = parseMeterHealth({
      ...page,
      items: [page.items[0], error],
      affected_users: 1,
      affected_lines: 2,
    });
    expect(result.expired).toBe(0);
    expect(result.items[1].reason).toBe(reason);
    expect(result.items[1].sampled_at).toBeUndefined();
  }
});
