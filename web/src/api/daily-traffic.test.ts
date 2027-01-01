import { afterEach, expect, it, vi } from 'vitest';
import { readDailyTraffic } from './daily-traffic';

const calendar = {
  start: '2026-12-01',
  end: '2026-12-07',
  earliest: '2026-11-08',
  today: '2026-12-07',
  timezone: 'Asia/Shanghai',
  billing_mode: 'both',
};
const record = {
  day_start: '2026-11-30T16:00:00Z',
  day_end: '2026-12-01T16:00:00Z',
  sampled_at: '2026-12-01T16:00:00Z',
  quality: 0,
  rx_bytes: '123',
  tx_bytes: '0',
};

function respond(data: unknown) {
  vi.stubGlobal('location', { origin: 'http://localhost' });
  const requests: Request[] = [];
  vi.stubGlobal('fetch', async (request: Request) => {
    requests.push(request);
    return new Response(JSON.stringify(data));
  });
  return requests;
}
afterEach(() => vi.unstubAllGlobals());

it('公开查询始终省略控制台凭据并只发日历参数', async () => {
  const requests = respond({ calendar, items: [record] });
  const signal = new AbortController().signal;
  await readDailyTraffic('node-a', 'public', 'month', '2026-12', signal);
  await readDailyTraffic('node-a', 'console', '7d', '2026-11', signal);
  expect(requests[0].credentials).toBe('omit');
  expect(requests[0].url).toBe(
    'http://localhost/api/v1/status/nodes/node-a/traffic/daily?range=month&month=2026-12',
  );
  expect(requests[1].credentials).toBe('same-origin');
  expect(requests[1].url).toBe('http://localhost/api/v1/nodes/node-a/traffic/daily?range=7d');
});
it.each([
  { calendar: { ...calendar, start: '2026-11-01' }, items: [] },
  { calendar: { ...calendar, timezone: 'Local' }, items: [] },
  { calendar: { ...calendar, end: '2026-12-08' }, items: [] },
  { calendar, items: [{ ...record, tx_bytes: '-1' }] },
  { calendar, items: [{ ...record, quality: 16 }] },
  { items: [] },
])('拒绝无效的日历或计数器', async (data) => {
  respond(data);
  await expect(
    readDailyTraffic('n', 'public', '7d', undefined, new AbortController().signal),
  ).rejects.toMatchObject({ kind: 'invalid-response' });
});

it.each(['console', 'public'] as const)('按区间数校验 %s 的日流量响应', async (scope) => {
  const first = Date.parse(record.day_start);
  const items = Array.from({ length: 1025 }, (_, index) => {
    const start = first + index * 60_000;
    return {
      ...record,
      day_start: new Date(start).toISOString(),
      day_end: new Date(start + 60_000).toISOString(),
      sampled_at: new Date(start + 60_000).toISOString(),
    };
  });
  const read = () => readDailyTraffic('n', scope, '7d', undefined, new AbortController().signal);
  respond({ calendar, items: items.slice(0, 1024) });
  expect((await read()).items).toHaveLength(1024);
  respond({ calendar, items });
  await expect(read()).rejects.toMatchObject({ kind: 'invalid-response' });
});
