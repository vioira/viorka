import { describe, expect, it } from 'vitest';
import type { ProbeResult, RealityCandidate } from '@/api/reality-probe';
import { catalogGroupOf, normalizeRealityTarget, sortCatalogRows } from './RealityTargetFields';

describe('normalizeRealityTarget', () => {
  it('appends :443 to bare hostnames, IPv4, and IPv6 addresses', () => {
    expect(normalizeRealityTarget('www.python.org')).toBe('www.python.org:443');
    expect(normalizeRealityTarget('  example.org  ')).toBe('example.org:443');
    expect(normalizeRealityTarget('1.1.1.1')).toBe('1.1.1.1:443');
    expect(normalizeRealityTarget('2001:db8::1')).toBe('[2001:db8::1]:443');
    expect(normalizeRealityTarget('[2001:db8::1]')).toBe('[2001:db8::1]:443');
  });

  it('preserves targets that already specify a port or non-host input', () => {
    expect(normalizeRealityTarget('www.python.org:8443')).toBe('www.python.org:8443');
    expect(normalizeRealityTarget('[2001:db8::1]:8443')).toBe('[2001:db8::1]:8443');
    expect(normalizeRealityTarget('https://example.org')).toBe('https://example.org');
    expect(normalizeRealityTarget('   ')).toBe('');
  });
});

describe('catalogGroupOf', () => {
  it('maps catalog categories into filter groups', () => {
    expect(catalogGroupOf('日本高校')).toBe('university');
    expect(catalogGroupOf('Python 包仓库')).toBe('registry');
    expect(catalogGroupOf('Linux 镜像')).toBe('mirror');
    expect(catalogGroupOf('Firefox 扩展')).toBe('mirror');
    expect(catalogGroupOf('Rust 软件分发')).toBe('mirror');
    expect(catalogGroupOf('Homebrew 元数据')).toBe('mirror');
    expect(catalogGroupOf('航空公司')).toBe('other');
  });
});

describe('sortCatalogRows', () => {
  const catalog: RealityCandidate[] = [
    { domain: 'slow.example', category: '美国高校' },
    { domain: 'fail.example', category: '航空公司' },
    { domain: 'fast.example', category: 'Linux 镜像' },
    { domain: 'partial.example', category: '新加坡高校' },
    { domain: 'untested.example', category: 'Python 包仓库' },
  ];
  const results: Record<string, ProbeResult> = {
    'slow.example': { successes: 3, average_ms: 68, names: ['slow.example'], failure: '' },
    'fail.example': { successes: 0, average_ms: 0, names: [], failure: 'h2' },
    'fast.example': { successes: 3, average_ms: 18, names: ['fast.example'], failure: '' },
    'partial.example': {
      successes: 2,
      average_ms: 25,
      names: ['partial.example'],
      failure: 'timeout',
    },
  };

  it('orders tested passing domains by success count and latency in recommend mode', () => {
    expect(sortCatalogRows(catalog, results, 'recommend').map((item) => item.domain)).toEqual([
      'fast.example',
      'slow.example',
      'partial.example',
      'fail.example',
      'untested.example',
    ]);
  });

  it('keeps catalog order in default mode or before any test results arrive', () => {
    expect(sortCatalogRows(catalog, results, 'default').map((item) => item.domain)).toEqual(
      catalog.map((item) => item.domain),
    );
    expect(sortCatalogRows(catalog, {}, 'recommend').map((item) => item.domain)).toEqual(
      catalog.map((item) => item.domain),
    );
  });
});
