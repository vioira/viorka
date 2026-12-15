import { afterEach, expect, it, vi } from 'vitest';
import { installApiTransport } from './client';
import { listOutbounds } from './outbounds';
import { listProtocolPresets } from './protocol-presets';

afterEach(() => vi.unstubAllGlobals());

it('协议预设和出口的 REST 与 WS 检索保留组合条件、页码和匹配总数，清空后不带旧条件', async () => {
  const requests: unknown[] = [];
  const page = { items: [], total: 31 };
  vi.stubGlobal('location', { origin: 'http://localhost' });
  vi.stubGlobal('fetch', async (request: Request) => {
    const url = new URL(request.url);
    requests.push([url.pathname, Object.fromEntries(url.searchParams)]);
    return Response.json(page);
  });

  const signal = new AbortController().signal;
  async function readPages() {
    const presets = await listProtocolPresets(2, signal, 20, {
      q: '东京 + Vision',
      compat: 'referenceable',
    });
    const outbounds = await listOutbounds(2, signal, 20, { q: '出口:443', protocol: 'http' });
    expect([presets.total, outbounds.total]).toEqual([31, 31]);
    await listProtocolPresets(1, signal, 20);
    await listOutbounds(1, signal, 20);
  }
  await readPages();
  const uninstall = installApiTransport(async (method, params) => {
    requests.push([method, params.query]);
    return page;
  });
  try {
    await readPages();
  } finally {
    uninstall();
  }
  const first = { pageIndex: '1', pageSize: '20' };
  const preset = { pageIndex: '2', pageSize: '20', q: '东京 + Vision', compat: 'referenceable' };
  const outbound = { pageIndex: '2', pageSize: '20', q: '出口:443', protocol: 'http' };
  expect(requests).toEqual([
    ['/api/v1/protocol-presets', preset],
    ['/api/v1/outbounds', outbound],
    ['/api/v1/protocol-presets', first],
    ['/api/v1/outbounds', first],
    ['listProtocolPresets', preset],
    ['listOutbounds', outbound],
    ['listProtocolPresets', first],
    ['listOutbounds', first],
  ]);
});
