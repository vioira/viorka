import { afterEach, expect, it, vi } from 'vitest';
import { installApiTransport } from './client';
import {
  getMemberTraffic,
  getPortalTraffic,
  type MemberTraffic,
  type MemberTrafficQuery,
} from './member-traffic';

const query = {
  kind: 'subscription',
  tz: 'UTC',
  granularity: 'day',
  range: '7d',
} as const satisfies MemberTrafficQuery;
const amounts = {
  total_bytes: '9223372036854775808',
  upload_bytes: '1',
  download_bytes: '9223372036854775807',
  undirected_bytes: '0',
  estimated_bytes: '2',
  delayed_bytes: '8',
};
const period = { start: '2026-12-07T00:00:00Z', end: '2026-12-08T00:00:00Z' };
const response: MemberTraffic = {
  kind: query.kind,
  tz: query.tz,
  granularity: query.granularity,
  ...amounts,
  ...period,
  server_time: period.end,
  available_from: period.start,
  available_kinds: ['subscription', 'relay'],
  items: [
    {
      ...amounts,
      ...period,
      current: false,
      has_gap: true,
      has_estimate: true,
      observed_hours: 2,
      elapsed_hours: 24,
    },
  ],
};

function respond(data: unknown, status = 200) {
  vi.stubGlobal('location', { origin: 'http://localhost' });
  const requests: Request[] = [];
  vi.stubGlobal('fetch', async (request: Request) => {
    requests.push(request);
    return Response.json(data, { status });
  });
  return requests;
}

afterEach(() => vi.unstubAllGlobals());

it('管理员与门户按需走 REST，门户请求只带令牌和日历参数', async () => {
  const requests = respond(response);
  const signal = new AbortController().signal;
  const rpc = vi.fn();
  const uninstall = installApiTransport(rpc);
  try {
    expect(await getMemberTraffic('member-a', query, signal)).toEqual(response);
    expect(await getPortalTraffic('token-a', query, signal)).toEqual(response);
    expect(rpc).not.toHaveBeenCalled();
    expect(requests.map((r) => new URL(r.url).pathname)).toEqual([
      '/api/v1/members/member-a/traffic',
      '/api/v1/subscription-links/token-a/portal/traffic',
    ]);
    for (const req of requests) {
      expect(req.method).toBe('GET');
      expect(Object.fromEntries(new URL(req.url).searchParams)).toEqual(query);
    }
  } finally {
    uninstall();
  }
});

it.each([
  { ...response, kind: 'relay' },
  { ...response, tz: 'Asia/Shanghai' },
  { ...response, granularity: 'hour' },
  { ...response, available_from: '' },
  { ...response, items: [] },
  { ...response, items: Array(32).fill(response.items[0]) },
  { ...response, total_bytes: Number(amounts.total_bytes) },
  { ...response, total_bytes: '9223372036854775807' },
  { ...response, upload_bytes: null },
  { ...response, delayed_bytes: amounts.total_bytes },
  { ...response, items: [{ ...response.items[0], estimated_bytes: '-1' }] },
])('拒绝口径、时间、精度或分项不一致的响应', async (body) => {
  respond(body);
  await expect(getMemberTraffic('m', query, new AbortController().signal)).rejects.toMatchObject({
    kind: 'invalid-response',
  });
});

it('无效令牌的错误不携带请求对象和地址', async () => {
  respond({ code: 'not_found' }, 404);
  const token = 'a'.repeat(64);
  const result = await getPortalTraffic(token, query, new AbortController().signal).catch(
    (error) => error,
  );
  expect(result).toMatchObject({ kind: 'http', status: 404 });
  expect(JSON.stringify(result)).not.toContain(token);
  expect(result).not.toHaveProperty('request');
});
