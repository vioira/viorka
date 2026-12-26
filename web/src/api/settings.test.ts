import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import {
  getAgentHeaderPolicy,
  getAgentHeaderSecret,
  saveAgentHeaderPolicy,
} from './agent-user-agent';
import { onApiDenied, onApiWrite } from './client';
import { parseResourceChange } from './realtime';
import {
  changePassword,
  createBackup,
  downloadBackup,
  listBackups,
  restoreBackup,
  saveSettings,
  saveTurnstileSettings,
} from './settings';
import { acceptInvitation, inviteUser } from './users';

const session = {
  user: { id: 'test', username: 'test', role: 'admin' as const },
  csrf_token: 'test-csrf',
  expires_at: '2030-01-01T00:00:00Z',
};
beforeEach(() => vi.stubGlobal('location', { origin: 'http://localhost' }));
afterEach(() => vi.unstubAllGlobals());
const panelSettings = {
  revision: 7,
  panel_name: 'Test',
  public_origin: 'https://panel.example.com',
  heartbeat_timeout_seconds: 60,
  realtime_updates: true,
  offline_alert_minutes: 5,
  auto_backup: true,
};

it('keeps custom Agent headers out of URLs and requests secrets explicitly', async () => {
  const requests: Request[] = [];
  vi.stubGlobal('fetch', async (r: Request) => {
    requests.push(r.clone());
    return Response.json({});
  });
  await getAgentHeaderPolicy();
  await saveAgentHeaderPolicy(session, 3, { action: 'prepare', value: 'node-alpha' });
  await getAgentHeaderSecret();
  const base = 'http://localhost/api/v1/settings/agent-user-agent';
  expect(requests.map((r) => [r.method, r.url])).toEqual([
    ['GET', base],
    ['PUT', base],
    ['GET', `${base}/secret`],
  ]);
  expect(requests[1].headers.get('X-CSRF-Token')).toBe('test-csrf');
  expect(await requests[1].json()).toEqual({ revision: 3, action: 'prepare', value: 'node-alpha' });
});

it('sends revision, CSRF and existing probe limits and preserves concurrent update failures', async () => {
  let captured: Request | undefined;
  vi.stubGlobal('fetch', async (request: Request) => {
    captured = request.clone();
    return Response.json(
      { code: 'conflict', message: '资源状态冲突，请刷新后重试' },
      { status: 409 },
    );
  });
  const settings = {
    ...panelSettings,
    tcp_probe_concurrency: 1,
    tcp_probe_low_resource_concurrency: 30,
  };
  await expect(saveSettings(session, settings)).rejects.toMatchObject({ status: 409 });
  expect(captured?.headers.get('X-CSRF-Token')).toBe('test-csrf');
  expect(await captured?.json()).toEqual(settings);
});
it('sends both probe limits when updating legacy panel settings', async () => {
  let body: unknown;
  vi.stubGlobal('fetch', async (request: Request) => {
    body = await request.json();
    return Response.json({ settings: body, active_origin: panelSettings.public_origin });
  });
  await saveSettings(session, panelSettings);
  expect(body).toEqual({
    ...panelSettings,
    tcp_probe_concurrency: 8,
    tcp_probe_low_resource_concurrency: 2,
  });
});
it.each([0, -1, 31, 1.5, Number.NaN])('blocks invalid probe concurrency %s', async (value) => {
  const fetch = vi.fn();
  vi.stubGlobal('fetch', fetch);
  for (const key of ['tcp_probe_concurrency', 'tcp_probe_low_resource_concurrency']) {
    await expect(saveSettings(session, { ...panelSettings, [key]: value })).rejects.toThrow('整数');
  }
  expect(fetch).not.toHaveBeenCalled();
});
it('submits passwords only in the authenticated body and accepts 204', async () => {
  let captured: Request | undefined;
  vi.stubGlobal('fetch', async (request: Request) => {
    captured = request.clone();
    return new Response(null, { status: 204 });
  });
  await expect(changePassword(session, 'old-password', 'new-password')).resolves.toBeUndefined();
  expect(captured?.url).toBe('http://localhost/api/v1/auth/password');
  expect(await captured?.json()).toEqual({
    current_password: 'old-password',
    new_password: 'new-password',
  });
});
it('submits a bodyless backup with a stable retry key and reads status on invalidation', async () => {
  const requests: Request[] = [];
  const accepted = { id: 'job', status: 'running', phase: 'exporting' };
  vi.stubGlobal('fetch', async (r: Request) => {
    requests.push(r.clone());
    if (r.method === 'POST') return Response.json(accepted, { status: 202 });
    return Response.json({ items: [accepted], active_id: 'job', total: 1 });
  });
  await expect(createBackup(session, 'retry-1')).resolves.toEqual(accepted);
  await expect(createBackup(session, 'retry-1')).resolves.toEqual(accepted);
  for (const r of requests) {
    expect(r.url).toBe('http://localhost/api/v1/backups');
    expect(r.headers.get('Idempotency-Key')).toBe('retry-1');
    expect(r.headers.get('X-CSRF-Token')).toBe(session.csrf_token);
    expect(r.body).toBeNull();
  }
  expect(parseResourceChange({ kind: 'backup.updated' }).kind).toBe('backup.updated');
  await expect(listBackups()).resolves.toMatchObject({ active_id: 'job', items: [accepted] });
  expect(requests).toHaveLength(3);
  expect(requests[2].method).toBe('GET');
});

it('preserves the distinct backup_busy conflict for concurrent submissions', async () => {
  vi.stubGlobal('fetch', async () =>
    Response.json({ code: 'backup_busy', message: '备份进行中' }, { status: 409 }),
  );
  await expect(createBackup(session, 'second')).rejects.toMatchObject({
    status: 409,
    code: 'backup_busy',
  });
});

it('reports a scheduled restore as pending restart', async () => {
  vi.stubGlobal('fetch', async () =>
    Response.json({ state: 'pending_restart', id: 'snapshot' }, { status: 202 }),
  );
  await expect(restoreBackup(session, 'snapshot', 'test-password')).resolves.toEqual({
    state: 'pending_restart',
    id: 'snapshot',
  });
});
it('handles one-time invitations without credentials in URLs', async () => {
  const requests: Request[] = [];
  vi.stubGlobal('fetch', async (request: Request) => {
    requests.push(request.clone());
    return request.url.endsWith('accept-invitation')
      ? new Response(null, { status: 204 })
      : Response.json(
          { id: 'id', token: 'one-time-token', expires_at: '2030-01-01T00:00:00Z' },
          { status: 201 },
        );
  });
  const invitation = await inviteUser(session, 'lin', 'lin@example.com', 'viewer');
  await acceptInvitation(invitation.token, 'new-password');
  expect(requests[0].headers.get('X-CSRF-Token')).toBe('test-csrf');
  expect(requests[1].url).toBe('http://localhost/api/v1/auth/accept-invitation');
  expect(await requests[1].json()).toEqual({ token: 'one-time-token', password: 'new-password' });
});

it('updates Turnstile settings with a revision and submits a secret only when supplied', async () => {
  const settings = {
    revision: 3,
    enabled: true,
    login_enabled: false,
    site_key: 'public-key',
    secret_configured: true,
  };
  const requests: Request[] = [];
  vi.stubGlobal('fetch', async (request: Request) => {
    requests.push(request.clone());
    return Response.json(settings);
  });
  await saveTurnstileSettings(session, settings, '');
  await saveTurnstileSettings(session, settings, 'replacement');
  const fields = { revision: 3, enabled: true, login_enabled: false, site_key: 'public-key' };
  expect(requests[0].url).toBe('http://localhost/api/v1/settings/turnstile');
  expect(requests[0].method).toBe('PUT');
  expect(requests[0].headers.get('X-CSRF-Token')).toBe('test-csrf');
  expect(await requests[0].json()).toEqual(fields);
  expect(await requests[1].json()).toEqual({ ...fields, secret_key: 'replacement' });
});

it('hands downloads to the browser after an authenticated metadata check', async () => {
  const link = { href: '', download: '', click: vi.fn() };
  vi.stubGlobal('document', { createElement: vi.fn(() => link) });
  const response = new Response(null, { headers: { 'Content-Type': 'application/octet-stream' } });
  const blob = vi.spyOn(response, 'blob');
  const fetch = vi.fn().mockResolvedValue(response);
  vi.stubGlobal('fetch', fetch);
  const write = vi.fn();
  const unsubscribe = onApiWrite(write);
  try {
    await downloadBackup('snapshot');
  } finally {
    unsubscribe();
  }
  expect(write).not.toHaveBeenCalled();
  expect(fetch).toHaveBeenCalledTimes(1);
  expect(fetch.mock.calls[0][0]).toMatchObject({
    url: 'http://localhost/api/v1/backups/snapshot/download',
    method: 'HEAD',
    credentials: 'same-origin',
    redirect: 'error',
    cache: 'no-store',
  });
  expect(blob).not.toHaveBeenCalled();
  expect(link.href).toBe('/api/v1/backups/snapshot/download');
  expect(link.download).toBe('snapshot.backup');
  expect(link.click).toHaveBeenCalledTimes(1);
});

it.each([401, 403, 404, 200])(
  'does not download an error or HTML response (%s)',
  async (status) => {
    const createElement = vi.fn();
    vi.stubGlobal('document', { createElement });
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValue(
          new Response(null, { status, headers: { 'Content-Type': 'text/html' } }),
        ),
    );
    const denied = vi.fn();
    const unsubscribe = onApiDenied(denied);
    try {
      await expect(downloadBackup('snapshot')).rejects.toMatchObject(
        status === 200 ? { kind: 'invalid-response' } : { kind: 'http', status },
      );
    } finally {
      unsubscribe();
    }
    expect(denied).toHaveBeenCalledTimes(status === 401 || status === 403 ? 1 : 0);
    expect(createElement).not.toHaveBeenCalled();
  },
);

it('does not start a download if the metadata check loses its connection', async () => {
  const createElement = vi.fn();
  vi.stubGlobal('document', { createElement });
  vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('fetch failed')));
  await expect(downloadBackup('snapshot')).rejects.toThrow('请检查网络后重试');
  expect(createElement).not.toHaveBeenCalled();
});
