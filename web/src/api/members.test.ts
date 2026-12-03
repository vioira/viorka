import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import {
  changeMemberSubscriptionLink,
  getMemberPortal,
  listMembers,
  rotateMemberGrant,
  updateMemberSubscription,
} from './members';

const session = {
  user: { id: 'admin', username: 'admin', role: 'admin' as const },
  csrf_token: 'csrf',
  expires_at: '2030-01-01T00:00:00Z',
};

beforeEach(() => vi.stubGlobal('location', { origin: 'http://localhost' }));
afterEach(() => vi.unstubAllGlobals());

it('sends search and filter together with the opaque member cursor', async () => {
  const page = { items: [], counts: { all: 230 }, next_cursor: 'new+cursor' };
  const fetch = vi.fn(async (request: Request) => {
    const url = new URL(request.url);
    expect(url.pathname).toBe('/api/v1/members');
    expect(Object.fromEntries(url.searchParams)).toEqual({
      q: 'older member',
      status: 'attention',
      after: 'opaque+cursor',
      limit: '20',
    });
    return Response.json(page);
  });
  vi.stubGlobal('fetch', fetch);

  const controller = new AbortController();
  await expect(
    listMembers('older member', 'attention', 'opaque+cursor', 20, controller.signal),
  ).resolves.toEqual(page);
  expect(fetch).toHaveBeenCalledOnce();
});

it('loads a member portal using the subscription token without session cookies', async () => {
  const token = 'a'.repeat(64);
  const portal = { username: 'alice', relay_routes: [] };
  const fetch = vi.fn(async (request: Request) => {
    expect(new URL(request.url).pathname).toBe(`/api/v1/subscription-links/${token}/portal`);
    expect(request.credentials).toBe('omit');
    expect(request.headers.has('X-CSRF-Token')).toBe(false);
    return Response.json(portal);
  });
  vi.stubGlobal('fetch', fetch);

  await expect(getMemberPortal(token, new AbortController().signal)).resolves.toEqual(portal);
  expect(fetch).toHaveBeenCalledOnce();
});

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
