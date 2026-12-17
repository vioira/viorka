import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import {
  batchUpdateMemberTags,
  changeMemberSubscriptionLink,
  createMemberTag,
  deleteMemberTag,
  getMemberGrantLink,
  getMemberPortal,
  getPortalGrantLink,
  listMembers,
  listMemberTags,
  rotateMemberGrant,
  setMemberTags,
  updateMemberSubscription,
  updateMemberTag,
} from './members';

const session = {
  user: { id: 'admin', username: 'admin', role: 'admin' as const },
  csrf_token: 'csrf',
  expires_at: '2030-01-01T00:00:00Z',
};

beforeEach(() => vi.stubGlobal('location', { origin: 'http://localhost' }));
afterEach(() => vi.unstubAllGlobals());

it('sends search and filter together with the member page index', async () => {
  const page = { items: [], counts: { all: 230 }, total: 40 };
  const fetch = vi.fn(async (request: Request) => {
    const url = new URL(request.url);
    expect(url.pathname).toBe('/api/v1/members');
    expect(Object.fromEntries(url.searchParams)).toEqual({
      q: 'older member',
      status: 'attention',
      pageIndex: '2',
      pageSize: '20',
    });
    return Response.json(page);
  });
  vi.stubGlobal('fetch', fetch);

  const controller = new AbortController();
  await expect(listMembers('older member', 'attention', 2, 20, controller.signal)).resolves.toEqual(
    page,
  );
  expect(fetch).toHaveBeenCalledOnce();
});

it('loads a member portal using the subscription token and same-origin access cookie', async () => {
  const token = 'a'.repeat(64);
  const portal = { username: 'alice', relay_routes: [] };
  const fetch = vi.fn(async (request: Request) => {
    expect(new URL(request.url).pathname).toBe(`/api/v1/subscription-links/${token}/portal`);
    expect(request.credentials).toBe('same-origin');
    expect(request.headers.has('X-CSRF-Token')).toBe(false);
    return Response.json(portal);
  });
  vi.stubGlobal('fetch', fetch);

  await expect(getMemberPortal(token, new AbortController().signal)).resolves.toEqual(portal);
  expect(fetch).toHaveBeenCalledOnce();
});

it('requests one grant link with the credentials for the current surface', async () => {
  const requests: Request[] = [];
  const result = { url: 'vless://test@example.net:443' };
  vi.stubGlobal('fetch', async (request: Request) => {
    requests.push(request.clone());
    return Response.json(result);
  });

  const token = 'a'.repeat(64);
  const signal = new AbortController().signal;
  await expect(getMemberGrantLink(session, 'alice', 'engine', 'service', signal)).resolves.toEqual(
    result,
  );
  await expect(getPortalGrantLink(token, 'engine', 'service', signal)).resolves.toEqual(result);
  expect(
    requests.map((r) => [
      r.method,
      new URL(r.url).pathname,
      r.credentials,
      r.headers.get('X-CSRF-Token'),
    ]),
  ).toEqual([
    ['POST', '/api/v1/members/alice/grants/engine/service/connection', 'same-origin', 'csrf'],
    [
      'GET',
      `/api/v1/subscription-links/${token}/grants/engine/service/connection`,
      'same-origin',
      null,
    ],
  ]);
});

it.each([null, {}, { url: 1 }, { url: '  ' }, { url: 'not a link' }])(
  'rejects malformed grant links on both surfaces before copying or showing a QR code (%j)',
  async (result) => {
    vi.stubGlobal('fetch', async () => Response.json(result));
    const signal = new AbortController().signal;
    const invalid = { kind: 'invalid-response' };
    await expect(getMemberGrantLink(session, 'alice', 'e', 's', signal)).rejects.toMatchObject(
      invalid,
    );
    await expect(getPortalGrantLink('token', 'e', 's', signal)).rejects.toMatchObject(invalid);
  },
);

it('uses the member ID and correct optimistic version for link and grant writes', async () => {
  const requests: Request[] = [];
  vi.stubGlobal('fetch', async (request: Request) => {
    requests.push(request.clone());
    return request.url.endsWith('/grants/e/s/rotate')
      ? new Response(null, { status: 204 })
      : Response.json({ id: 'm' });
  });

  const edit = { name: 'member', rule_ids: ['rule'], services: [], mihomo_port: 7890, version: 8 };
  await updateMemberSubscription(session, 'm', edit);
  await changeMemberSubscriptionLink(session, 'm', 9, 'revoke');
  await rotateMemberGrant(session, 'm', 'e', 's', 4);

  await expect(Promise.all(requests.map((request) => request.json()))).resolves.toEqual([
    edit,
    { version: 9 },
    { version: 4 },
  ]);
  expect(
    requests.map((request) => [
      request.method,
      new URL(request.url).pathname,
      request.headers.get('X-CSRF-Token'),
    ]),
  ).toEqual([
    ['PUT', '/api/v1/members/m/subscription', 'csrf'],
    ['POST', '/api/v1/members/m/subscription/revoke', 'csrf'],
    ['POST', '/api/v1/members/m/grants/e/s/rotate', 'csrf'],
  ]);
});

it('sends member tag filters and executes tag CRUD and batch endpoints with CSRF', async () => {
  const requests: Request[] = [];
  vi.stubGlobal('fetch', async (request: Request) => {
    requests.push(request.clone());
    if (request.method === 'DELETE') return new Response(null, { status: 204 });
    return Response.json({ items: [], total: 0, updated_count: 2 });
  });

  const signal = new AbortController().signal;
  await listMembers('', 'all', 1, 20, signal, { tagIds: ['t1', 't2'], tagMode: 'all' });
  await listMembers('', 'all', 1, 20, signal, { untagged: true });
  await listMemberTags(signal);
  await createMemberTag(session, { name: 'VIP', tone: 'info' });
  await updateMemberTag(session, 't1', { name: '核心', tone: 'success' });
  await setMemberTags(session, 'm1', ['t1']);
  await batchUpdateMemberTags(session, {
    member_ids: ['m1', 'm2'],
    add_tag_ids: ['t1'],
    remove_tag_ids: ['t2'],
  });
  await deleteMemberTag(session, 't2');

  const urls = requests.map((r) => new URL(r.url));
  expect(Object.fromEntries(urls[0].searchParams)).toEqual({
    tags: 't1,t2',
    tag_mode: 'all',
    pageIndex: '1',
    pageSize: '20',
  });
  expect(Object.fromEntries(urls[1].searchParams)).toEqual({
    untagged: 'true',
    pageIndex: '1',
    pageSize: '20',
  });
  expect(
    requests
      .slice(2)
      .map((r) => [r.method, new URL(r.url).pathname, r.headers.get('X-CSRF-Token')]),
  ).toEqual([
    ['GET', '/api/v1/member-tags', null],
    ['POST', '/api/v1/member-tags', 'csrf'],
    ['PATCH', '/api/v1/member-tags/t1', 'csrf'],
    ['PUT', '/api/v1/members/m1/tags', 'csrf'],
    ['POST', '/api/v1/members/batch-tags', 'csrf'],
    ['DELETE', '/api/v1/member-tags/t2', 'csrf'],
  ]);
});
