import { createMemoryRouter } from 'react-router';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { loginLoader, requireSession, revalidateSession } from './auth-loaders';

const session = {
  user: { id: 'test-user', username: 'operator', role: 'operator' as const },
  csrf_token: 'test-csrf',
  expires_at: '2030-01-01T00:00:00Z',
};

beforeEach(() => vi.stubGlobal('location', { origin: 'http://localhost' }));
afterEach(() => vi.unstubAllGlobals());

function respond(status: number, body: unknown = {}) {
  const requests: Request[] = [];
  const fetcher = vi.fn().mockImplementation(async (request: Request) => {
    requests.push(request.clone());
    return new Response(JSON.stringify(body), {
      status,
      headers: { 'Content-Type': 'application/json' },
    });
  });
  vi.stubGlobal('fetch', fetcher);
  return Object.assign(fetcher, { requests });
}

describe('session routes', () => {
  it('redirects an unauthenticated protected request to login', async () => {
    respond(401);
    const router = createMemoryRouter(
      [
        { path: '/overview', loader: requireSession },
        { path: '/login', loader: loginLoader },
      ],
      { initialEntries: ['/overview'] },
    );
    try {
      await vi.waitFor(() => expect(router.state.location.pathname).toBe('/login'));
      expect(router.state.errors).toBeNull();
    } finally {
      router.dispose();
    }
  });

  it('rejects a response claiming a subscription user has a console session', async () => {
    respond(200, { ...session, user: { ...session.user, role: 'member' } });
    const router = createMemoryRouter([{ path: '/overview', loader: requireSession }], {
      initialEntries: ['/overview'],
    });
    try {
      await vi.waitFor(() => expect(router.state.errors).not.toBeNull());
      expect(router.state.loaderData).toEqual({});
    } finally {
      router.dispose();
    }
  });

  it('restores a cookie session after a direct page load', async () => {
    const fetcher = respond(200, session);
    const router = createMemoryRouter([{ path: '/overview', loader: requireSession }], {
      initialEntries: ['/overview'],
    });
    try {
      await vi.waitFor(() => expect(router.state.initialized).toBe(true));
      expect(Object.values(router.state.loaderData)).toContainEqual(session);
      const request = fetcher.requests[0];
      expect(request.url).toBe('http://localhost/api/v1/auth/session');
      expect(request.credentials).toBe('same-origin');
      expect(request.signal).toBeInstanceOf(AbortSignal);
    } finally {
      router.dispose();
    }
  });

  it('redirects an authenticated login visit to the protected page', async () => {
    const fetcher = respond(200, session);
    const router = createMemoryRouter(
      [
        { path: '/overview', loader: requireSession },
        { path: '/login', loader: loginLoader },
      ],
      { initialEntries: ['/login'] },
    );
    try {
      await vi.waitFor(() => expect(router.state.location.pathname).toBe('/overview'));
      expect(fetcher.requests.some((r) => r.url.endsWith('/auth/login/options'))).toBe(false);
    } finally {
      router.dispose();
    }
  });

  it.each(['', 'public-site-key'])('登录表单首次显示前已取得验证配置 %s', async (siteKey) => {
    const fetcher = respond(200, { turnstile_site_key: siteKey });
    fetcher.mockResolvedValueOnce(new Response(null, { status: 401 }));
    const router = createMemoryRouter([{ path: '/login', id: 'login', loader: loginLoader }], {
      initialEntries: ['/login'],
    });
    try {
      await vi.waitFor(() => expect(router.state.initialized).toBe(true));
      expect(router.state.loaderData.login).toEqual({ siteKey, error: null });
      expect(fetcher.requests[0].url).toBe('http://localhost/api/v1/auth/login/options');
    } finally {
      router.dispose();
    }
  });

  it('keeps service failures as route errors instead of redirecting to login', async () => {
    respond(503);
    const router = createMemoryRouter([{ path: '/overview', loader: requireSession }], {
      initialEntries: ['/overview'],
    });
    try {
      await vi.waitFor(() => expect(router.state.errors).not.toBeNull());
      expect(router.state.location.pathname).toBe('/overview');
    } finally {
      router.dispose();
    }
  });

  it('keeps public root status route unauthenticated alongside pathless protected layout', async () => {
    const fetcher = respond(401);
    const router = createMemoryRouter(
      [
        { path: '/', element: null },
        { path: '/status/:nodeId', element: null },
        { path: '/login', loader: loginLoader },
        {
          loader: requireSession,
          children: [{ path: 'overview', element: null }],
        },
      ],
      { initialEntries: ['/'] },
    );
    try {
      await vi.waitFor(() => expect(router.state.initialized).toBe(true));
      expect(router.state.location.pathname).toBe('/');
      expect(fetcher).not.toHaveBeenCalled();

      await router.navigate('/status/node-1');
      expect(router.state.location.pathname).toBe('/status/node-1');
      expect(fetcher).not.toHaveBeenCalled();

      await router.navigate('/overview');
      await vi.waitFor(() => expect(router.state.location.pathname).toBe('/login'));
      expect(fetcher.requests.map((request) => new URL(request.url).pathname)).toEqual([
        '/api/v1/auth/session',
        '/api/v1/auth/session',
        '/api/v1/auth/login/options',
      ]);
      expect(router.state.errors).toBeNull();
      expect(Object.values(router.state.loaderData)).toContainEqual({
        siteKey: null,
        error: expect.any(String),
      });
    } finally {
      router.dispose();
    }
  });
});

it('keeps the session on overview query filter changes', async () => {
  const fetcher = respond(200, session);
  const router = createMemoryRouter(
    [{ path: '/overview', loader: requireSession, shouldRevalidate: revalidateSession }],
    { initialEntries: ['/overview'] },
  );
  try {
    await vi.waitFor(() => expect(router.state.initialized).toBe(true));
    await router.navigate('/overview?range=month&traffic=rx&insight=health');
    expect(fetcher).toHaveBeenCalledTimes(1);
  } finally {
    router.dispose();
  }
});

it('keeps the session on detail tab switches and revalidates other navigation', async () => {
  const fetcher = respond(200, session);
  const router = createMemoryRouter(
    [{ path: '/nodes/:id', loader: requireSession, shouldRevalidate: revalidateSession }],
    { initialEntries: ['/nodes/a?tab=overview'] },
  );
  await vi.waitFor(() => expect(router.state.initialized).toBe(true));
  expect(fetcher).toHaveBeenCalledTimes(1);
  await router.navigate('/nodes/a?tab=settings&range=24h');
  expect(fetcher).toHaveBeenCalledTimes(1);
  await router.navigate('/nodes/b?tab=settings');
  expect(fetcher).toHaveBeenCalledTimes(2);
  router.revalidate();
  await vi.waitFor(() => expect(fetcher).toHaveBeenCalledTimes(3));
  router.dispose();
});

it('keeps the session while typing proxy filters and refreshes it on a resource change', async () => {
  const fetcher = respond(200, session);
  const router = createMemoryRouter(
    [{ path: '/proxy/services', loader: requireSession, shouldRevalidate: revalidateSession }],
    { initialEntries: ['/proxy/services'] },
  );
  try {
    await vi.waitFor(() => expect(router.state.initialized).toBe(true));
    await router.navigate('/proxy/services?q=x');
    await router.navigate('/proxy/services?q=xr&status=running');
    expect(fetcher).toHaveBeenCalledTimes(1);
    await router.navigate('/proxy/services?q=xr&status=running&service=abc');
    expect(fetcher).toHaveBeenCalledTimes(2);
  } finally {
    router.dispose();
  }
});

it('keeps the session while filtering and paging tasks or audits', async () => {
  const fetcher = respond(200, session);
  const router = createMemoryRouter(
    [{ path: '/operations/:page', loader: requireSession, shouldRevalidate: revalidateSession }],
    { initialEntries: ['/operations/tasks'] },
  );
  try {
    await vi.waitFor(() => expect(router.state.initialized).toBe(true));
    await router.navigate('/operations/tasks?state=failed&pageIndex=2&q=ab');
    expect(fetcher).toHaveBeenCalledTimes(1);
    await router.navigate('/operations/audit-logs');
    await router.navigate('/operations/audit-logs?kind=user&actor=u1&pageSize=20&pageIndex=3');
    expect(fetcher).toHaveBeenCalledTimes(2);
  } finally {
    router.dispose();
  }
});
