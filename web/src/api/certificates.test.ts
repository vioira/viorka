import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Session } from './auth';
import {
  certificateDeployFeedback,
  certificateExpiry,
  createCertificate,
  deleteCertificate,
  deployCertificate,
  deploymentStateMeta,
  getCertificate,
  getCertificateScanner,
  listCertificates,
  previewCertificateVersion,
  reconcileCertificateNode,
  runCertificateScan,
  setCertificateGrants,
  summarizeDeploymentProgress,
  updateCertificateScanner,
  uploadCertificateVersion,
} from './certificates';

const session: Session = {
  csrf_token: 'csrf-secret',
  expires_at: '2026-12-02T00:00:00Z',
  user: { id: 'u-1', username: 'admin', role: 'admin' },
};

beforeEach(() => vi.stubGlobal('location', { origin: 'http://localhost' }));
afterEach(() => vi.unstubAllGlobals());

describe('certificates api client', () => {
  it('passes node_id and sni filters for node service certificate selection', async () => {
    let seenUrl: URL | undefined;
    vi.stubGlobal('fetch', async (request: Request) => {
      seenUrl = new URL(request.url);
      return Response.json({ items: [], total: 1 });
    });

    await listCertificates({
      node_id: 'node-hk-01',
      sni: 'hy2.edge.example.com',
      source: 'directory',
      pageSize: 100,
    });

    expect(seenUrl?.pathname).toBe('/api/v1/certificates');
    expect(Object.fromEntries(seenUrl?.searchParams ?? [])).toEqual({
      pageSize: '100',
      pageIndex: '1',
      source: 'directory',
      node_id: 'node-hk-01',
      sni: 'hy2.edge.example.com',
    });
    await listCertificates({ node_id: 'node-hk-01', status: 'available' });
    expect(seenUrl?.searchParams.get('status')).toBe('available');
    expect(seenUrl?.searchParams.get('node_id')).toBe('node-hk-01');
    expect(seenUrl?.searchParams.has('sni')).toBe(false);
    await listCertificates({ status: 'preset' });
    expect(seenUrl?.searchParams.get('status')).toBe('preset');
    expect(seenUrl?.searchParams.has('node_id')).toBe(false);
  });

  it('sends CSRF token across all certificate mutation endpoints', async () => {
    const calls: { method: string; path: string; csrf: string | null; body: unknown }[] = [];
    vi.stubGlobal('fetch', async (request: Request) => {
      const url = new URL(request.url);
      const raw =
        request.method === 'GET' || request.method === 'DELETE' ? '' : await request.text();
      calls.push({
        method: request.method,
        path: url.pathname,
        csrf: request.headers.get('X-CSRF-Token'),
        body: raw ? JSON.parse(raw) : undefined,
      });
      if (request.method === 'DELETE') return new Response(null, { status: 204 });
      return Response.json({ ok: true });
    });

    await getCertificate('cert_1');
    await createCertificate(
      {
        name: 'edge',
        fullchain_pem: 'CERT',
        privkey_pem: 'KEY',
        node_ids: ['node-1'],
      },
      session,
    );
    await previewCertificateVersion(
      'cert_1',
      { base_version: 1, fullchain_pem: 'CERT2', privkey_pem: 'KEY2' },
      session,
    );
    await uploadCertificateVersion(
      'cert_1',
      {
        base_version: 1,
        confirmation: 'sha256:abc',
        fullchain_pem: 'CERT2',
        privkey_pem: 'KEY2',
        deploy: true,
      },
      session,
    );
    await deployCertificate('cert_1', { version: 2 }, session);
    await setCertificateGrants('cert_1', ['node-1', 'node-2'], session);
    await reconcileCertificateNode('cert_1', 'node-2', session, true);
    await deleteCertificate('cert_1', session);
    await getCertificateScanner();
    await updateCertificateScanner(
      { revision: 1, enabled: true, daily_time: '03:30', timezone: 'Asia/Shanghai' },
      session,
    );
    await runCertificateScan(session);

    expect(calls.map((c) => `${c.method} ${c.path}`)).toEqual([
      'GET /api/v1/certificates/cert_1',
      'POST /api/v1/certificates',
      'POST /api/v1/certificates/cert_1/versions/preview',
      'POST /api/v1/certificates/cert_1/versions',
      'POST /api/v1/certificates/cert_1/deploy',
      'PUT /api/v1/certificates/cert_1/grants',
      'POST /api/v1/certificates/cert_1/nodes/node-2/reconcile',
      'DELETE /api/v1/certificates/cert_1',
      'GET /api/v1/certificates/scanner',
      'PUT /api/v1/certificates/scanner',
      'POST /api/v1/certificates/scanner/run',
    ]);
    for (const call of calls.filter((c) => c.method !== 'GET')) {
      expect(call.csrf).toBe('csrf-secret');
    }
  });

  it('shows a certificate with less than one day remaining as valid until expiry', () => {
    expect(certificateExpiry({ days_remaining: 0, expiring_soon: true })).toEqual({
      label: '不足 1 天',
      tone: 'warning',
    });
    expect(certificateExpiry({ days_remaining: -1, expiring_soon: true })).toEqual({
      label: '已过期',
      tone: 'danger',
    });
  });

  it('keeps queued, pending online, offline and unchanged deployment results distinct', () => {
    const empty = {
      certificate_id: 'cert_1',
      target_version: 2,
      dispatched_nodes: 0,
      pending_nodes: 0,
      pending_offline_nodes: 0,
      skipped_unchanged_nodes: 0,
    };
    expect(certificateDeployFeedback(empty)).toBe('当前没有服务引用此证书。');
    expect(certificateDeployFeedback({ ...empty, pending_nodes: 2 })).toBe('2 台在线待处理。');
    expect(
      certificateDeployFeedback({
        ...empty,
        dispatched_nodes: 1,
        pending_nodes: 2,
        pending_offline_nodes: 3,
        skipped_unchanged_nodes: 4,
      }),
    ).toBe('1 台已排入任务队列，2 台在线待处理，3 台离线待部署，4 台无需重复部署。');
  });

  it('summarizes deployment progress and states accurately', () => {
    expect(
      summarizeDeploymentProgress({
        total_nodes: 0,
        active_nodes: 0,
        pending_nodes: 0,
        failed_nodes: 0,
        unknown_nodes: 0,
        total_services: 0,
        active_services: 0,
      }),
    ).toMatchObject({ label: '未引用', tone: 'neutral', hasIssue: false });

    expect(
      summarizeDeploymentProgress({
        total_nodes: 3,
        active_nodes: 1,
        pending_nodes: 1,
        failed_nodes: 1,
        unknown_nodes: 0,
        total_services: 4,
        active_services: 2,
      }),
    ).toMatchObject({
      label: '1/3 已生效（1 失败，1 待部署）',
      tone: 'danger',
      ratio: 33,
      hasIssue: true,
    });

    expect(deploymentStateMeta('restore_pending')).toEqual({
      label: '恢复待核对',
      tone: 'warning',
    });
  });
});

it('routes certificate metadata over the browser socket and keeps PEM on REST', async () => {
  const { installApiTransport } = await import('./client');
  const rpc = vi.fn(async () => ({ items: [], total: 0 }));
  const restore = installApiTransport(rpc);
  const http = vi.fn(async () => Response.json({}));
  vi.stubGlobal('fetch', http);
  try {
    await listCertificates({ query: 'edge', source: 'manual', pageIndex: 2 });
    await getCertificateScanner();
    await getCertificate('cert_2');
    await reconcileCertificateNode('cert_2', 'node-2', session, true);
    await createCertificate({ name: 'edge', fullchain_pem: 'cert', privkey_pem: 'key' }, session);
    await previewCertificateVersion(
      'cert_2',
      { base_version: 1, fullchain_pem: 'cert', privkey_pem: 'key' },
      session,
    );
    await uploadCertificateVersion(
      'cert_2',
      {
        base_version: 1,
        confirmation: 'test',
        fullchain_pem: 'cert',
        privkey_pem: 'key',
        deploy: false,
      },
      session,
    );
    expect(rpc.mock.calls.map((args: unknown[]) => args[0])).toEqual([
      'listCertificates',
      'getCertificateScanner',
      'getCertificate',
      'reconcileCertificateNode',
    ]);
    expect(rpc).toHaveBeenCalledWith(
      'listCertificates',
      expect.objectContaining({
        query: { query: 'edge', source: 'manual', pageIndex: '2', pageSize: '50' },
      }),
      expect.anything(),
    );
    expect(rpc).toHaveBeenCalledWith(
      'reconcileCertificateNode',
      expect.objectContaining({ id: 'cert_2', node_id: 'node-2', body: { force_retry: true } }),
      expect.anything(),
    );
    expect(http).toHaveBeenCalledTimes(3);
  } finally {
    restore();
  }
});
