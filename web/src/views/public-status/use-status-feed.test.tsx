import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { MemoryRouter, Route, Routes, useNavigate, useParams, useSearchParams } from 'react-router';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { ApiError } from '@/api/client';
import { readStatus, type StatusNode, type StatusPage } from '@/api/public-status';
import { PublicStatusLayout, useOverviewCache } from './overview-cache';
import { useStatusFeed } from './use-status-feed';

const report = vi.hoisted(() => vi.fn());
vi.mock('@/hooks/use-toast-feedback', () => ({ useToastFeedback: () => ['', report] }));
vi.mock('@/api/public-status', async (original) => ({
  ...(await original<typeof import('@/api/public-status')>()),
  readStatus: vi.fn(),
}));

const at = '2026-12-18T08:00:00Z';
const node: StatusNode = {
  id: 'a',
  alias: 'A',
  group: 'Test',
  country: 'JP',
  online: true,
  tags: [],
  lines: [],
  speeds: [],
  price: '123.45',
  currency: 'USD',
  months: 6,
  expires: '2027-04-01T08:00:00Z',
  os: 'Debian',
  ipv4: true,
  ipv6: false,
  ip_at: null,
  uptime: null,
  uptime_at: null,
  lifetime: null,
  fast: null,
  full: null,
};
const overview: StatusPage = {
  live: true,
  at,
  show_billing: true,
  nodes: [node, { ...node, id: 'b', alias: 'B' }],
  rates: { day: '2026-12-18', quotes: { CNY: { rate: 7.1, date: '2026-12-18' } } },
};
let root: Root;
let feed: ReturnType<typeof useStatusFeed>;
let cache: ReturnType<typeof useOverviewCache>;
let navigate: ReturnType<typeof useNavigate>;
const streams: StatusStream[] = [];
class StatusStream extends EventTarget {
  static CLOSED = 2;
  readyState = 1;
  onerror!: () => Promise<void>;
  constructor(readonly url: string) {
    super();
    if (streams.some((stream) => stream.readyState !== StatusStream.CLOSED))
      throw new Error('overlapping public streams');
    streams.push(this);
  }
  close() {
    this.readyState = StatusStream.CLOSED;
  }
  emit(event: string, value: unknown) {
    this.dispatchEvent(new MessageEvent(event, { data: JSON.stringify(value) }));
  }
}

function View({ nodeId }: { nodeId?: string }) {
  const [params] = useSearchParams();
  cache = useOverviewCache();
  feed = useStatusFeed(nodeId, params.has('range'));
  return null;
}

function RouteView() {
  navigate = useNavigate();
  const { nodeId } = useParams();
  return <View key={nodeId ?? ''} nodeId={nodeId} />;
}

beforeEach(async () => {
  streams.length = 0;
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true);
  const doc = Object.assign(new EventTarget(), { hidden: false });
  vi.stubGlobal('document', doc);
  vi.stubGlobal(
    'window',
    Object.assign(new EventTarget(), {
      HTMLIFrameElement: class {},
      setInterval,
      clearInterval,
      setTimeout,
      clearTimeout,
    }),
  );
  vi.stubGlobal('EventSource', StatusStream);
  root = createRoot(
    Object.assign(new EventTarget(), {
      nodeType: 1,
      tagName: 'DIV',
      ownerDocument: doc,
    }) as unknown as HTMLElement,
  );
  await act(async () =>
    root.render(
      <MemoryRouter>
        <Routes>
          <Route element={<PublicStatusLayout />}>
            <Route path="/" element={<RouteView />} />
            <Route path="/status/:nodeId" element={<RouteView />} />
          </Route>
          <Route path="/other" element={null} />
        </Routes>
      </MemoryRouter>,
    ),
  );
});

afterEach(async () => {
  await act(async () => root.unmount());
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  vi.mocked(readStatus).mockReset();
  report.mockClear();
});

it('预填详情和返回总览时只复用公开概览，等新快照后才应用增量', async () => {
  expect(feed.page).toBeNull();
  await act(async () => streams[0].emit('snapshot', overview));
  expect(feed.page?.nodes[0].price).toBe('123.45');
  await act(async () => streams[0].emit('delta', { at, nodes: { a: { uptime: 4321 } } }));
  const updated = feed.page;
  await act(async () => navigate('/status/a'));
  expect(streams[1].url).toBe('/api/v1/status/events?node=a');
  expect(feed).toMatchObject({ cached: true, loading: true, streamConnected: false });
  expect(feed.page?.nodes).toHaveLength(1);
  expect(feed.page?.nodes[0]).toMatchObject({
    id: 'a',
    uptime: 4321,
    price: null,
    currency: '',
    months: null,
    expires: null,
  });
  expect(feed.page?.rates.quotes).toBeNull();
  expect(updated?.nodes[0].price).toBe('123.45');
  await act(async () => {
    streams[0].emit('withdrawn', {});
    streams[1].emit('delta', { at, nodes: { a: { uptime: 0 } } });
  });
  expect(feed.page?.nodes[0].uptime).toBe(4321);
  await act(async () =>
    streams[1].emit('snapshot', {
      ...overview,
      nodes: [{ ...node, lines: [{ slot: 4, name: '详情线路', history: [] }] }],
    }),
  );
  expect(feed.cached).toBe(false);
  expect(feed.page?.nodes[0].lines).toHaveLength(1);
  await act(async () => navigate('/status/b?range=1h'));
  expect(streams[2].url).toBe('/api/v1/status/events?node=b&view=summary');
  expect(feed.page?.nodes[0].id).toBe('b');
  await act(async () => navigate('/'));
  expect(streams[3].url).toBe('/api/v1/status/events');
  expect(feed.page?.nodes.map((n) => n.id)).toEqual(['a', 'b']);
  expect(feed.page?.nodes[0].lines).toEqual([]);
  expect(feed.page?.nodes[0].uptime).toBe(4321);
  expect(feed.cached).toBe(true);
  await act(async () => streams[3].emit('snapshot', { ...overview, nodes: [overview.nodes[1]] }));
  expect(feed.page?.nodes.map((n) => n.id)).toEqual(['b']);
  expect(feed).toMatchObject({ cached: false, loading: false, streamConnected: true });
  expect(readStatus).not.toHaveBeenCalled();
});

it('历史查询拒绝会话后，增量不能重新开放长时间范围，下一份详情快照重新确认权限', async () => {
  await act(async () => navigate('/status/a?range=7d'));
  const detail = { ...overview, nodes: [node], extended_history: true };
  await act(async () => streams[1].emit('snapshot', detail));
  expect(feed.page?.extended_history).toBe(true);
  await act(async () => feed.revokeExtendedHistory());
  await act(async () => streams[1].emit('delta', { at, nodes: { a: { uptime: 10 } } }));
  expect(feed.page?.extended_history).toBe(false);
  expect(feed.page?.nodes[0].uptime).toBe(10);
  await act(async () => streams[1].emit('snapshot', detail));
  expect(feed.page?.extended_history).toBe(true);
  await act(async () => streams[1].emit('snapshot', { ...overview, nodes: [node] }));
  expect(feed.page?.extended_history).toBeUndefined();
});

it('读取不会续期，静态快照停止订阅，离开公开路由后清空内存', async () => {
  const clock = vi.spyOn(Date, 'now').mockReturnValue(1000);
  await act(async () => streams[0].emit('snapshot', { ...overview, live: false }));
  expect(streams[0].readyState).toBe(StatusStream.CLOSED);
  expect(feed.streamConnected).toBe(false);
  clock.mockReturnValue(60_999);
  await act(async () => navigate('/status/a'));
  expect(feed.cached).toBe(true);
  clock.mockReturnValue(61_000);
  await act(async () => navigate(-1));
  expect(feed.page).toBeNull();
  await act(async () => streams[2].emit('snapshot', overview));
  await act(async () => navigate('/other'));
  await act(async () => navigate('/'));
  expect(feed.page).toBeNull();
});

it('撤回立即清理可见内容和总览，旧连接与迟到的 HTTP 结果不能恢复它们', async () => {
  await act(async () => streams[0].emit('snapshot', overview));
  await act(async () => navigate('/status/a'));
  let resolve!: (page: StatusPage) => void;
  vi.mocked(readStatus).mockReturnValueOnce(
    new Promise((done) => {
      resolve = done;
    }),
  );
  await act(async () => {
    const pending = streams[1].onerror();
    streams[1].emit('withdrawn', {});
    streams[1].emit('snapshot', overview);
    resolve({ ...overview, nodes: [node] });
    await pending;
  });
  expect(feed).toMatchObject({ page: null, absent: true, cached: false });
  await act(async () => navigate('/'));
  expect(feed.page).toBeNull();
});

it('详情期间目录撤销其它节点后不再回显过期总览', async () => {
  await act(async () => streams[0].emit('snapshot', overview));
  await act(async () => navigate('/status/a'));
  cache?.checkDirectory(overview.nodes);
  expect(cache?.read()).toBeDefined();
  cache?.checkDirectory([node]);
  await act(async () => navigate(-1));
  expect(feed.page).toBeNull();
});

it('HTTP 兜底只填充当前画面，重连快照前不接收增量，迟到的 HTTP 也不能覆盖新基线', async () => {
  vi.mocked(readStatus).mockResolvedValueOnce(overview);
  await act(async () => streams[0].onerror());
  expect(feed).toMatchObject({ cached: false, loading: false, streamConnected: false });
  await act(async () => streams[0].emit('delta', { at, nodes: { a: { alias: '过早' } } }));
  expect(feed.page?.nodes[0].alias).toBe('A');
  await act(async () => navigate('/status/a'));
  let resolve!: (page: StatusPage) => void;
  vi.mocked(readStatus).mockReturnValueOnce(
    new Promise((done) => {
      resolve = done;
    }),
  );
  await act(async () => {
    const fallback = streams[1].onerror();
    streams[1].emit('snapshot', { ...overview, nodes: [{ ...node, alias: '已确认' }] });
    resolve({ ...overview, nodes: [node] });
    await fallback;
  });
  expect(feed.page?.nodes[0].alias).toBe('已确认');
  expect(feed.streamConnected).toBe(true);
});

it.each([401, 403, 404])('首次重连读取返回 %i 时撤销缓存', async (status) => {
  await act(async () => streams[0].emit('snapshot', overview));
  await act(async () => navigate('/status/a'));
  vi.mocked(readStatus).mockRejectedValueOnce(new ApiError('unavailable', 'http', status));
  await act(async () => streams[1].onerror());
  expect(feed.page).toBeNull();
  expect(feed.absent).toBe(status === 404);
  expect(cache?.read()).toBeUndefined();
});

it('断线期间保留已展示内容，不轮询，重连基线到达前忽略增量', async () => {
  await act(async () => streams[0].emit('snapshot', overview));
  await act(async () => navigate('/status/a'));
  await act(async () => navigate(-1));
  vi.mocked(readStatus).mockRejectedValueOnce(new ApiError('offline', 'network'));
  await act(async () => streams[2].onerror());
  await act(async () => streams[2].onerror());
  expect(readStatus).toHaveBeenCalledTimes(1);
  expect(feed).toMatchObject({ cached: true, loading: false, streamConnected: false });
  await act(async () => streams[2].emit('snapshot', overview));
  expect(feed.streamConnected).toBe(true);
  await act(async () => streams[2].onerror());
  await act(async () => streams[2].emit('delta', { at, nodes: { a: { alias: 'stale' } } }));
  expect(feed.page?.nodes[0].alias).toBe('A');
  await act(async () => streams[2].emit('snapshot', { ...overview, nodes: [] }));
  expect(feed.page?.nodes).toEqual([]);
});
