import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import type { Session } from './auth';
import {
  batchDeleteNodes,
  canRetireOfflineNode,
  defaultPublicHost,
  deleteNode,
  getNode,
  getNodeMetrics,
  listAllNodes,
  listNodes,
  MAX_BATCH_DELETE_NODES,
  nodeEngineLabel,
  nodeRegion,
  nodeState,
  recheckSingboxMetering,
} from './nodes';

const node = {
  id: 'node-1',
  name: '东京',
  kind: 'nat',
  state: 'pending',
  last_seen_at: '',
  os: '',
  arch: '',
  agent_version: '',
};
beforeEach(() => vi.stubGlobal('location', { origin: 'http://localhost' }));
afterEach(() => vi.unstubAllGlobals());
it('reads real node fields and sends the page index', async () => {
  let url: URL | undefined;
  vi.stubGlobal('fetch', async (request: Request) => {
    url = new URL(request.url);
    return Response.json({ items: [node], total: 51 });
  });
  expect(await listNodes(2)).toEqual({ items: [node], total: 51 });
  expect(url?.pathname).toBe('/api/v1/nodes');
  expect(url?.searchParams.get('pageIndex')).toBe('2');
  expect(url?.searchParams.get('pageSize')).toBe('50');
  expect(nodeState(node.state)).toBe('待注册');
  expect(nodeState('unexpected')).toBe('未知');
});
it.each([
  null,
  {},
  { items: null },
  { items: [{ ...node, id: '' }], total: 1 },
  { items: [{ ...node, cpu_cores: 0 }], total: 1 },
  { items: [{ ...node, engine_capable: 'false' }], total: 1 },
  { items: [{ ...node, engine_capable: true, engine_profile: 'realm' }], total: 1 },
  {
    items: [{ ...node, state: 'online', engine_capable: false, engine_profile: 'realm' }],
    total: 1,
  },
  {
    items: [{ ...node, state: 'online', engine_capable: true, engine_profile: 'unsupported' }],
    total: 1,
  },
  { items: [{ ...node, last_seen_at: 'invalid' }], total: 1 },
  { items: [{ ...node, metrics: { received_at: 'invalid' } }], total: 1 },
])('rejects malformed responses rather than reporting an empty inventory', async (body) => {
  vi.stubGlobal('fetch', async () => Response.json(body));
  await expect(listNodes()).rejects.toMatchObject({ kind: 'invalid-response' });
});
it('shows engine management only when the current connection has reported its capability', () => {
  expect(nodeEngineLabel(node)).toBeUndefined();
  expect(nodeEngineLabel({ state: 'offline', engine_capable: false })).toBeUndefined();
  expect(nodeEngineLabel({ state: 'online' })).toBeUndefined();
  expect(nodeEngineLabel({ state: 'online', engine_capable: false })).toBe('无引擎管理');
  expect(nodeEngineLabel({ state: 'online', engine_capable: true })).toBe('可管理引擎');
  for (const engine_profile of ['sing-box', 'realm', 'xray'] as const) {
    expect(nodeEngineLabel({ state: 'online', engine_capable: true, engine_profile })).toBe(
      `仅 ${engine_profile}`,
    );
    expect(
      nodeEngineLabel({ state: 'offline', engine_capable: true, engine_profile }),
    ).toBeUndefined();
  }
});
it('can read inventory without requesting monitoring data on any page', async () => {
  const page = Array.from({ length: 50 }, (_, i) => ({ ...node, id: String(i) }));
  vi.stubGlobal('fetch', async (request: Request) => {
    const params = new URL(request.url).searchParams;
    expect(params.get('metrics')).toBe('false');
    return Response.json({ items: params.get('pageIndex') === '1' ? page : [], total: 50 });
  });
  expect(await listAllNodes(undefined, false)).toEqual(page);
});
it('distinguishes an empty inventory from an unauthorized request', async () => {
  vi.stubGlobal('fetch', async () => Response.json({ items: [], total: 0 }));
  expect(await listNodes()).toEqual({ items: [], total: 0 });
  vi.stubGlobal('fetch', async () => Response.json({ code: 'unauthorized' }, { status: 401 }));
  await expect(listNodes()).rejects.toMatchObject({ status: 401 });
});
it('reads persisted distribution and dual-stack inventory', async () => {
  const inventory = {
    sampled_at: '2026-10-31T08:00:00Z',
    os_id: 'debian',
    os_name: 'Debian GNU/Linux 12',
    os_version: '12',
    public_ipv4: '8.8.8.8',
    public_ipv6: '',
    errors: ['public_ipv6_unavailable'],
  };
  vi.stubGlobal('fetch', async () => Response.json({ items: [{ ...node, inventory }], total: 1 }));
  expect((await listNodes()).items[0].inventory).toEqual(inventory);
  expect(defaultPublicHost({ domain: 'node.example.net', inventory })).toBe('node.example.net');
  expect(defaultPublicHost({ inventory })).toBe('8.8.8.8');
  expect(
    defaultPublicHost({ inventory: { ...inventory, public_ipv4: '', public_ipv6: '2001:db8::1' } }),
  ).toBe('2001:db8::1');
  expect(defaultPublicHost({})).toBe('');
});
it.each([null, { os_name: 'Debian' }, { sampled_at: 'invalid' }])(
  'rejects malformed asset snapshots',
  async (inventory) => {
    vi.stubGlobal('fetch', async () =>
      Response.json({ items: [{ ...node, inventory }], total: 1 }),
    );
    await expect(listNodes()).rejects.toMatchObject({ kind: 'invalid-response' });
  },
);

it('reads a single node directly and rejects another node identity', async () => {
  let path = '';
  vi.stubGlobal('fetch', async (request: Request) => {
    path = new URL(request.url).pathname;
    return Response.json(node);
  });
  expect(await getNode(node.id)).toEqual(node);
  expect(path).toBe('/api/v1/nodes/node-1');
  await expect(getNode('other')).rejects.toMatchObject({ kind: 'invalid-response' });
});
it('preserves missing, unauthorized and malformed response errors', async () => {
  for (const status of [401, 403, 404, 500]) {
    vi.stubGlobal('fetch', async () => Response.json({ code: 'error' }, { status }));
    await expect(getNode(node.id)).rejects.toMatchObject({ status });
  }
  vi.stubGlobal('fetch', async () => Response.json({ id: node.id }));
  await expect(getNode(node.id)).rejects.toMatchObject({ kind: 'invalid-response' });
});

it.each([true, false])('returns the newly reported sing-box capability (%s)', async (capable) => {
  vi.stubGlobal('fetch', async (request: Request) => {
    expect(request.method).toBe('POST');
    expect(new URL(request.url).pathname).toBe('/api/v1/nodes/node-1/singbox-metering-check');
    expect(request.headers.get('X-CSRF-Token')).toBe('csrf');
    expect(await request.text()).toBe('');
    return Response.json({ singbox_users_capable: capable });
  });
  await expect(recheckSingboxMetering(node.id, { csrf_token: 'csrf' } as Session)).resolves.toBe(
    capable,
  );
});

it('rejects an unconfirmed or malformed sing-box capability response', async () => {
  vi.stubGlobal('fetch', async () => Response.json({ singbox_users_capable: 'true' }));
  await expect(
    recheckSingboxMetering(node.id, { csrf_token: 'csrf' } as Session),
  ).rejects.toMatchObject({ kind: 'invalid-response' });
});

it('deletes a node with CSRF and accepts an empty 204 response', async () => {
  let sent: Request | undefined;
  vi.stubGlobal('fetch', async (request: Request) => {
    sent = request;
    return new Response(null, { status: 204 });
  });
  await expect(deleteNode(node.id, { csrf_token: 'csrf' } as Session)).resolves.toBeUndefined();
  expect(sent?.method).toBe('DELETE');
  expect(sent && new URL(sent.url).pathname).toBe('/api/v1/nodes/node-1');
  expect(sent?.headers.get('X-CSRF-Token')).toBe('csrf');
});

it.each([401, 403, 404, 409, 503])('preserves deletion failures (%s)', async (status) => {
  vi.stubGlobal('fetch', async () =>
    Response.json({ code: 'node_tasks_active', message: '请先处理任务' }, { status }),
  );
  await expect(deleteNode(node.id, { csrf_token: 'csrf' } as Session)).rejects.toMatchObject({
    status,
    message: '请先处理任务',
  });
});

it('batch deletes deduplicated nodes with CSRF and parses partial failures', async () => {
  let sent: Request | undefined;
  let body: unknown;
  vi.stubGlobal('fetch', async (request: Request) => {
    sent = request;
    body = await request.json();
    return Response.json({
      deleted_ids: ['node-1'],
      failed: [{ id: 'node-2', code: 'node_in_use', message: '节点仍有配置依赖' }],
    });
  });
  const result = await batchDeleteNodes(['node-1', 'node-2', 'node-1'], {
    csrf_token: 'csrf',
  } as Session);
  expect(sent?.method).toBe('POST');
  expect(sent && new URL(sent.url).pathname).toBe('/api/v1/nodes/batch-delete');
  expect(sent?.headers.get('X-CSRF-Token')).toBe('csrf');
  expect(body).toEqual({ node_ids: ['node-1', 'node-2'] });
  expect(result).toEqual({
    deleted_ids: ['node-1'],
    failed: [{ id: 'node-2', code: 'node_in_use', message: '节点仍有配置依赖' }],
  });
});

it('offers offline removal only for offline and disabled nodes', () => {
  const states = ['pending', 'offline', 'online', 'disabled', 'unknown'];
  expect(states.filter((state) => canRetireOfflineNode({ state }))).toEqual([
    'offline',
    'disabled',
  ]);
});

it('requires an explicit offline removal request and a matching receipt for a single node', async () => {
  const session = { csrf_token: 'csrf' } as Session;
  const options = { retireOffline: true };
  await expect(deleteNode('', session, options)).rejects.toMatchObject({
    kind: 'invalid-response',
  });
  vi.stubGlobal('fetch', async (request: Request) => {
    expect(request.method).toBe('POST');
    expect(new URL(request.url).pathname).toBe('/api/v1/nodes/batch-delete');
    expect(request.headers.get('X-CSRF-Token')).toBe('csrf');
    expect(await request.json()).toEqual({ node_ids: [node.id], retire_offline: true });
    return Response.json({ deleted_ids: [node.id], failed: [] });
  });
  await expect(deleteNode(node.id, session, options)).resolves.toBeUndefined();

  const failure = { id: node.id, code: 'node_not_offline', message: '请确认管理连接已断开后重试' };
  vi.stubGlobal('fetch', async () => Response.json({ deleted_ids: [], failed: [failure] }));
  await expect(deleteNode(node.id, session, options)).rejects.toMatchObject({
    code: failure.code,
    message: failure.message,
  });
  for (const receipt of [
    { deleted_ids: [], failed: [] },
    { deleted_ids: ['other'], failed: [] },
    { deleted_ids: [node.id], failed: [failure] },
  ]) {
    vi.stubGlobal('fetch', async () => Response.json(receipt));
    await expect(deleteNode(node.id, session, options)).rejects.toMatchObject({
      kind: 'invalid-response',
    });
  }
});

it('keeps offline removal explicit across chunks and reports blocked landings', async () => {
  const ids = Array.from({ length: MAX_BATCH_DELETE_NODES + 1 }, (_, i) => `n-${i}`);
  const landing = { id: ids.at(-1), code: 'node_relay_landing', message: '请先更换落地服务' };
  const sent: unknown[] = [];
  vi.stubGlobal('fetch', async (request: Request) => {
    const body = await request.json();
    sent.push(body);
    return Response.json(
      sent.length === 1
        ? { deleted_ids: body.node_ids, failed: [] }
        : { deleted_ids: [], failed: [landing] },
    );
  });
  const result = await batchDeleteNodes(ids, { csrf_token: 'csrf' } as Session, {
    retireOffline: true,
  });
  expect(sent).toEqual([
    { node_ids: ids.slice(0, -1), retire_offline: true },
    { node_ids: ids.slice(-1), retire_offline: true },
  ]);
  expect(result).toEqual({ deleted_ids: ids.slice(0, -1), failed: [landing] });
});

it('chunks large batch delete requests at 256 nodes and rejects malformed responses', async () => {
  const chunks: number[] = [];
  vi.stubGlobal('fetch', async (request: Request) => {
    const payload = (await request.json()) as { node_ids: string[] };
    chunks.push(payload.node_ids.length);
    return Response.json({ deleted_ids: payload.node_ids, failed: [] });
  });
  const ids = Array.from({ length: MAX_BATCH_DELETE_NODES + 2 }, (_, i) => `n-${i}`);
  const result = await batchDeleteNodes(ids, { csrf_token: 'csrf' } as Session);
  expect(chunks).toEqual([MAX_BATCH_DELETE_NODES, 2]);
  expect(result.deleted_ids).toHaveLength(MAX_BATCH_DELETE_NODES + 2);
  expect(result.failed).toEqual([]);

  vi.stubGlobal('fetch', async () => Response.json({ deleted_ids: ['n-1'] }));
  await expect(batchDeleteNodes(['n-1'], { csrf_token: 'csrf' } as Session)).rejects.toMatchObject({
    kind: 'invalid-response',
  });
});

it('maps batchDeleteNodes onto the browser WebSocket operation table', async () => {
  const { browserOperation } = await import('./browser-operations');
  expect(browserOperation('POST', '/nodes/batch-delete')).toEqual({
    method: 'batchDeleteNodes',
    id: undefined,
  });
});

it('automatically reads every page, handling exact multiples without an extra request', async () => {
  const page = Array.from({ length: 50 }, (_, i) => ({ ...node, id: `node-${i}` }));
  const requestedPages: string[] = [];
  vi.stubGlobal('fetch', async (request: Request) => {
    const after = new URL(request.url).searchParams.get('pageIndex') ?? '';
    requestedPages.push(after);
    return Response.json({ items: after === '1' ? page : [], total: 50 });
  });
  expect(await listAllNodes()).toEqual(page);
  expect(requestedPages).toEqual(['1']);
});

it.each([0, 49, 50, 51, 100, 101, 1000])(
  'reads %i inventory items in batches of 100 with metric summaries',
  async (total) => {
    const metrics = {
      received_at: '2026-11-29T12:00:00Z',
      expires_at: '2026-11-29T12:02:00Z',
      cpu: 0,
      memory: null,
    };
    const items = Array.from({ length: total }, (_, i) => ({ ...node, id: `node-${i}`, metrics }));
    let count = 0;
    vi.stubGlobal('fetch', async (request: Request) => {
      const query = new URL(request.url).searchParams;
      const start = count * 100;
      count++;
      expect(Object.fromEntries(query)).toEqual({ pageIndex: String(count), pageSize: '100' });
      return Response.json({ items: items.slice(start, start + 100), total });
    });
    expect(await listAllNodes(undefined, true, 100)).toEqual(items);
    expect(count).toBe(Math.max(1, Math.ceil(total / 100)));
  },
);

it('includes a short final page and rejects a failed later page', async () => {
  const page = Array.from({ length: 50 }, (_, i) => ({ ...node, id: `node-${i}` }));
  vi.stubGlobal('fetch', async (request: Request) =>
    Response.json({
      total: 51,
      items:
        new URL(request.url).searchParams.get('pageIndex') === '2'
          ? [{ ...node, id: 'last' }]
          : page,
    }),
  );
  expect((await listAllNodes()).map((item) => item.id)).toEqual([
    ...page.map((item) => item.id),
    'last',
  ]);
  vi.stubGlobal('fetch', async (request: Request) =>
    new URL(request.url).searchParams.get('pageIndex') === '2'
      ? Response.json({ code: 'forbidden' }, { status: 403 })
      : Response.json({ items: page, total: 100 }),
  );
  await expect(listAllNodes()).rejects.toMatchObject({ status: 403 });
});

it('rejects repeated pages and respects cancellation', async () => {
  const page = Array.from({ length: 50 }, (_, i) => ({ ...node, id: `node-${i}` }));
  vi.stubGlobal('fetch', async () => Response.json({ items: page, total: 100 }));
  await expect(listAllNodes()).rejects.toMatchObject({ kind: 'invalid-response' });
  const controller = new AbortController();
  controller.abort();
  await expect(listAllNodes(controller.signal)).rejects.toMatchObject({ name: 'AbortError' });
});

it('reads and displays persisted IP locations without inventing missing cities', async () => {
  const location = { country_code: 'JP', subdivision: '东京都', city: '东京' };
  vi.stubGlobal('fetch', async () => Response.json({ ...node, location }));
  expect((await getNode(node.id)).location).toEqual(location);
  expect(nodeRegion(location)).toBe('日本东京');
  expect(nodeRegion({ country_code: 'JP', subdivision: '大阪府', city: '大阪' })).toBe('日本大阪');
  expect(nodeRegion({ country_code: 'CN', subdivision: '浙江', city: '杭州' })).toBe('中国杭州');
  expect(nodeRegion({ country_code: 'CN', subdivision: '浙江', city: '' })).toBe('中国浙江');
  expect(nodeRegion({ country_code: 'SG', subdivision: '', city: '新加坡' })).toBe('新加坡');
  expect(nodeRegion({ country_code: 'SG', subdivision: '', city: 'Singapore' })).toBe('新加坡');
  expect(nodeRegion({ country_code: 'US', subdivision: 'California', city: 'Los Angeles' })).toBe(
    '美国 Los Angeles',
  );
  expect(nodeRegion({ country_code: 'JP', subdivision: '', city: '' })).toBe('日本');
  expect(nodeRegion()).toBe('地区未知');
  expect(nodeRegion({ country_code: '', subdivision: '', city: '' })).toBe('地区未知');
});
it.each([null, { country_code: 'invalid', subdivision: '', city: '' }, { country_code: 'JP' }])(
  'rejects invalid location responses',
  async (location) => {
    vi.stubGlobal('fetch', async () => Response.json({ ...node, location }));
    await expect(getNode(node.id)).rejects.toMatchObject({ kind: 'invalid-response' });
  },
);

it('requests only five nodes for the overview', async () => {
  let url: URL | undefined;
  vi.stubGlobal('fetch', async (request: Request) => {
    url = new URL(request.url);
    return Response.json({ items: [node], total: 51 });
  });
  expect(await listNodes(1, undefined, 5)).toEqual({ items: [node], total: 51 });
  expect(url?.searchParams.get('pageSize')).toBe('5');
});

it('renames only the display name with a concurrency precondition and preserves conflict errors', async () => {
  const { renameNode } = await import('./nodes');
  vi.stubGlobal('fetch', async (request: Request) => {
    expect(request.method).toBe('PATCH');
    expect(request.headers.get('X-CSRF-Token')).toBe('csrf');
    expect(await request.json()).toEqual({ name: '新名称', expected_name: '东京' });
    return new Response(null, { status: 204 });
  });
  await renameNode('node-1', ' 新名称 ', '东京', { csrf_token: 'csrf' } as Session);
  vi.stubGlobal('fetch', async () => Response.json({ code: 'conflict' }, { status: 409 }));
  await expect(
    renameNode('node-1', 'other', '东京', { csrf_token: 'csrf' } as Session),
  ).rejects.toMatchObject({ status: 409 });
});

it('reads a single complete Panel snapshot without a range or a collection request', async () => {
  const snapshot = { received_at: '2026-12-05T00:00:00Z', stale: true, history: [] };
  const fetch = vi.fn(async (req: Request) => {
    expect(req.method).toBe('GET');
    expect(req.url).toBe('http://localhost/api/v1/nodes/node-1/metrics');
    return Response.json(snapshot);
  });
  vi.stubGlobal('fetch', fetch);
  const { signal } = new AbortController();
  expect(await getNodeMetrics('node-1', signal)).toEqual(snapshot);
  expect(fetch).toHaveBeenCalledTimes(1);
  fetch.mockResolvedValueOnce(Response.json({ ...snapshot, received_at: 'invalid' }));
  await expect(getNodeMetrics('node-1', signal)).rejects.toThrow('监控快照格式无效');
});
