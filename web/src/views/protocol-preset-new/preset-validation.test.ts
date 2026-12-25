import { expect, it } from 'vitest';
import type { PresetConfig } from '@/api/protocol-presets';
import {
  type PresetDraft,
  presetConfig,
  presetDraft,
  validatePresetDraft,
} from './preset-validation';

const config: PresetConfig = {
  name: 'Test',
  protocol: 'vless',
  port: 443,
  transport: 'tcp',
  security: 'reality',
  site: 'external',
  target: 'example.org:443',
  server_name: 'example.org',
  short_ids: [],
  fingerprint: 'chrome',
  path: '',
  cdn_host: '',
  certificate: '',
};
const base = presetDraft(config);
const tls: PresetDraft = {
  ...base,
  security: 'tls',
  transport: 'ws',
  site: '',
  target: '',
  certificate: 'letsencrypt',
  path: '/ws',
};

it.each([
  '188.239.1:443',
  '192.0.2.256:443',
  '0x7f.1:443',
  'example.org:65536',
  'example.org:+12',
  '[example.org]:443',
  '::1:443',
  'example.org',
  'https://example.org:443',
  'example.org:0',
  'example.org:443/path',
])('rejects invalid handshake target %s', (target) => {
  expect(validatePresetDraft({ ...base, target, server_name: 'example.org' }, [])?.field).toBe(
    'target',
  );
});
it.each(['192.0.2.3:80', '[2001:db8::1]:443'])('requires a separate SNI for %s', (target) => {
  expect(validatePresetDraft({ ...base, target, server_name: '' }, [])?.field).toBe('server_name');
  expect(validatePresetDraft({ ...base, target, server_name: 'example.org' }, [])).toBeUndefined();
});
it('accepts a catalog domain as SNI without a probe result and preserves saved selections', () => {
  expect(validatePresetDraft({ ...base, server_name: '' }, [])?.field).toBe('server_name');
  expect(validatePresetDraft(base, [])).toBeUndefined();
  expect(presetConfig(base, [])).toEqual(config);
  const independent = { ...config, server_name: 'sni.example' };
  expect(presetConfig(presetDraft(independent), [])).toEqual(independent);
});
it.each<[Partial<PresetDraft>, string]>([
  [{ name: '出'.repeat(43) }, 'name'],
  [{ name: 'test\u0001' }, 'name'],
  [{ port: '655350' }, 'port'],
  [{ port: '4e3' }, 'port'],
  [{ port: '0' }, 'port'],
  [{ server_name: '188.239.1' }, 'server_name'],
  [{ server_name: '[::1]' }, 'server_name'],
  [{ cdn_host: '192.0.2.1' }, 'cdn_host'],
  [{ certificate: 'self_signed' }, 'cdn_host'],
  [{ path: 'ws' }, 'path'],
  [{ path: '/ws?x' }, 'path'],
  [{ path: '/ws#x' }, 'path'],
  [{ path: '/a b' }, 'path'],
  [{ path: `/${'字'.repeat(86)}` }, 'path'],
])('identifies invalid field %#', (changes, field) => {
  expect(validatePresetDraft({ ...tls, ...changes }, [])?.field).toBe(field);
});
it('accepts saved-only combinations and optional TLS hostnames', () => {
  expect(validatePresetDraft(tls, [])).toBeUndefined();
  expect(
    validatePresetDraft({ ...tls, certificate: 'self_signed', cdn_host: 'cdn.example' }, []),
  ).toBeUndefined();
  expect(validatePresetDraft({ ...base, transport: 'xhttp', path: '/path' }, [])).toBeUndefined();
});
it('finds the offending Short ID and preserves empty-list semantics', () => {
  const ids = (values: string[]) => values.map((value, id) => ({ value, id }));
  expect(validatePresetDraft(base, ids(['', 'AB', 'ab']))?.field).toBe('short-id-2');
  expect(validatePresetDraft(base, ids(['abc']))?.field).toBe('short-id-0');
  expect(validatePresetDraft(base, ids(['ab'.repeat(9)]))?.field).toBe('short-id-0');
  expect(
    validatePresetDraft(base, ids(['00', '01', '02', '03', '04', '05', '06', '07', '08']))?.field,
  ).toBe('short-id-8');
  expect(presetConfig(base, ids([' ', ' AB '])).short_ids).toEqual(['ab']);
  expect(presetConfig(base, ids([' '])).short_ids).toEqual([]);
});

it('saves only Shadowsocks parameters when switching from a configured VLESS draft', () => {
  const draft: PresetDraft = { ...base, protocol: 'shadowsocks', method: 'aes-256-gcm' };
  const ids = [{ id: 1, value: 'abcd' }];
  expect(validatePresetDraft(draft, ids)).toBeUndefined();
  expect(validatePresetDraft({ ...draft, method: 'invalid' }, [])?.field).toBe('method');
  const saved = presetConfig(draft, ids);
  expect(saved).toEqual({
    name: base.name,
    protocol: 'shadowsocks',
    port: 443,
    method: 'aes-256-gcm',
    transport: 'tcp',
    security: '',
    fingerprint: '',
    short_ids: [],
    target: '',
    site: '',
    server_name: '',
    path: '',
    certificate: '',
    cdn_host: '',
  });
  expect(presetConfig(presetDraft(saved), [])).toEqual(saved);
  expect(presetConfig({ ...draft, protocol: 'vless' }, ids).method).toBeUndefined();
});

it.each(['hysteria2', 'tuic'] as const)(
  'saves optional panel certificate ID only for %s',
  (protocol) => {
    const draft: PresetDraft = {
      ...base,
      protocol,
      server_name: 'old.example',
      certificate_id: 'cert_edge',
      certificate_domains: ['*.example'],
    };
    const saved = presetConfig(draft, [{ id: 1, value: 'ab' }]);
    expect(saved).toMatchObject({
      protocol,
      transport: 'quic',
      security: 'tls',
      server_name: '',
      target: '',
      short_ids: [],
      method: undefined,
      certificate: '',
      certificate_id: 'cert_edge',
    });
    expect(saved.certificate_domains).toBeUndefined();
    expect(validatePresetDraft(draft, [])).toBeUndefined();
    expect(presetConfig(presetDraft(saved), [])).toEqual(saved);
    const optional = { ...draft, certificate_id: undefined };
    expect(validatePresetDraft(optional, [])).toBeUndefined();
    expect(presetConfig(optional, []).certificate_id).toBeUndefined();
    for (const certificate_id of ['edge', '*.example', 'cert_', 'cert_../edge']) {
      expect(validatePresetDraft({ ...draft, certificate_id }, [])?.field).toBe('certificate_id');
    }
    for (const other of ['vless', 'http', 'shadowsocks'] as const) {
      const switched = presetConfig({ ...draft, protocol: other }, []);
      expect(switched.certificate_id).toBeUndefined();
      expect(switched.certificate_domains).toBeUndefined();
    }
  },
);

it.each(['socks5', 'http'] as const)(
  'round-trips a plaintext %s preset with only TCP parameters',
  (protocol) => {
    const draft: PresetDraft = { ...base, protocol, method: 'aes-256-gcm', port: '1080' };
    const saved = presetConfig(draft, [{ id: 1, value: 'ab' }]);
    expect(saved).toEqual({
      protocol,
      name: base.name,
      port: 1080,
      transport: 'tcp',
      security: '',
      method: undefined,
      fingerprint: '',
      short_ids: [],
      target: '',
      site: '',
      server_name: '',
      path: '',
      certificate: '',
      cdn_host: '',
    });
    expect(validatePresetDraft(presetDraft(saved), [])).toBeUndefined();
    expect(validatePresetDraft({ ...draft, port: '65536' }, [])?.field).toBe('port');
    expect(presetConfig(presetDraft(saved), [])).toEqual(saved);
  },
);
