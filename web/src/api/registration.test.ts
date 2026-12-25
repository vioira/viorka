import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import type { Session } from './auth';
import {
  createRegistrationToken,
  listRegistrationRecords,
  listRegistrationTokens,
  type RegistrationOptions,
  registrationStatus,
  revokeRegistrationToken,
} from './registration';

const token = {
  id: 'batch',
  name: '香港部署',
  kind: 'nat',
  name_prefix: 'hk-',
  max_uses: 2,
  used_count: 0,
  created_by: 'admin',
  created_at: '2026-11-15T00:00:00Z',
  expires_at: '2026-11-16T00:00:00Z',
} as const;
const session = { csrf_token: 'csrf' } as Session;
beforeEach(() => vi.stubGlobal('location', { origin: 'http://localhost' }));
afterEach(() => vi.unstubAllGlobals());
it('creates a bounded batch token using CSRF and never retains a secret in list records', async () => {
  vi.stubGlobal('fetch', async (request: Request) => {
    expect(request.method).toBe('POST');
    expect(request.headers.get('X-CSRF-Token')).toBe('csrf');
    expect(await request.json()).toEqual({
      name: '香港部署',
      kind: 'nat',
      name_prefix: 'hk-',
      max_uses: 2,
      expires_in_hours: 24,
    });
    return Response.json({ ...token, token: 'a'.repeat(64) });
  });
  expect(
    (
      await createRegistrationToken(session, {
        name: '香港部署',
        kind: 'nat',
        name_prefix: 'hk-',
        max_uses: 2,
        expires_in_hours: 24,
      })
    ).token,
  ).toBe('a'.repeat(64));
  vi.stubGlobal('fetch', async (request: Request) => {
    const url = new URL(request.url);
    expect(url.searchParams.get('pageIndex')).toBe('2');
    expect(url.searchParams.get('pageSize')).toBe('20');
    return Response.json({ total: 21, items: [{ ...token, token: 'accidental-secret' }] });
  });
  expect(await listRegistrationTokens(2)).toEqual({
    items: [{ ...token, revoked_at: undefined }],
    total: 21,
  });
});
it('sends existing and new categories and reads live category IDs without retaining the secret', async () => {
  const options: RegistrationOptions = {
    name: token.name,
    kind: token.kind,
    name_prefix: token.name_prefix,
    max_uses: token.max_uses,
    expires_in_hours: 24,
    categories: {
      revision: 4,
      items: [
        { kind: 'group', id: 'group-1' },
        { kind: 'tag', id: 'relay' },
        { kind: 'tag', name: '香港' },
      ],
    },
  };
  const stored = { ...token, category_ids: ['group-1', 'relay', 'tag_2'] };
  vi.stubGlobal('fetch', async (request: Request) => {
    expect(await request.json()).toEqual(options);
    return Response.json({ ...stored, token: 'b'.repeat(64) });
  });
  expect((await createRegistrationToken(session, options)).category_ids).toEqual(
    stored.category_ids,
  );
  vi.stubGlobal('fetch', async () =>
    Response.json({ total: 1, items: [{ ...stored, token: 'accidental-secret' }] }),
  );
  expect((await listRegistrationTokens()).items).toEqual([stored]);
});
it.each([
  null,
  {},
  { items: null },
  { items: [{ ...token, used_count: 3 }], total: 1 },
  { items: [{ ...token, expires_at: 'bad' }], total: 1 },
  { items: [{ ...token, expires_at: 2026 }], total: 1 },
  { items: [{ ...token, revoked_at: null }], total: 1 },
  { items: [{ ...token, category_ids: null }], total: 1 },
  { items: [{ ...token, category_ids: 'g1' }], total: 1 },
  { items: [{ ...token, category_ids: ['g1', 'g1'] }], total: 1 },
  { items: [{ ...token, category_ids: ['invalid id'] }], total: 1 },
  { items: [{ ...token, category_ids: [42] }], total: 1 },
  {
    items: [{ ...token, category_ids: Array.from({ length: 257 }, (_, i) => String(i)) }],
    total: 1,
  },
])('rejects malformed token lists', async (body) => {
  vi.stubGlobal('fetch', async () => Response.json(body));
  await expect(listRegistrationTokens()).rejects.toMatchObject({ kind: 'invalid-response' });
});
it('revokes through the authenticated API without returning a false node state', async () => {
  vi.stubGlobal('fetch', async (request: Request) => {
    expect(request.method).toBe('DELETE');
    expect(request.headers.get('X-CSRF-Token')).toBe('csrf');
    return new Response(null, { status: 204 });
  });
  await revokeRegistrationToken(session, token.id);
  const now = Date.parse('2026-11-15T01:00:00Z');
  expect(registrationStatus(token, now)).toBe('可注册');
  expect(registrationStatus({ ...token, used_count: 2 }, now)).toBe('配额已用尽');
  expect(registrationStatus(token, Date.parse(token.expires_at))).toBe('已过期');
  expect(registrationStatus({ ...token, revoked_at: token.created_at }, now)).toBe('已撤销');
});
it('keeps deleted-node registrations and distinguishes failure from empty results', async () => {
  const record = {
    id: 'record',
    node_id: '',
    name: '',
    state: 'deleted',
    created_at: token.created_at,
  };
  vi.stubGlobal('fetch', async () => Response.json({ items: [record], total: 1 }));
  expect(await listRegistrationRecords(token.id)).toEqual({ items: [record], total: 1 });
  vi.stubGlobal('fetch', async () => Response.json({ code: 'unavailable' }, { status: 503 }));
  await expect(listRegistrationRecords(token.id)).rejects.toMatchObject({ status: 503 });
});
