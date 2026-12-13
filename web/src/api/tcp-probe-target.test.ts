import { expect, it } from 'vitest';
import { probeTargetKey, uniqueProbeKeys } from './tcp-probe-target';
import { isTCPProbeBatch, isTelemetrySettings } from './telemetry';

it.each([
  ['Example.COM.:00443', 'example.com:443', 'tcp:example.com:443'],
  ['[Example.COM.]:+443', 'example.com:443', 'tcp:example.com:443'],
  ['icmp:Example.COM.', 'icmp:example.com', 'icmp:example.com'],
  ['[2001:0DB8::0001]:80', '[2001:db8:0:0:0:0:0:1]:080', 'tcp:[2001:db8::1]:80'],
  ['icmp:2001:0db8::1', 'icmp:2001:db8:0:0:0:0:0:1', 'icmp:2001:db8::1'],
  ['[::ffff:192.0.2.1]:443', '192.0.2.1.:443', 'tcp:192.0.2.1:443'],
  ['icmp:::FFFF:c000:201', 'icmp:192.0.2.1', 'icmp:192.0.2.1'],
])(
  'uses the same key for %s and %s without merging methods or ports',
  (first, second, expected) => {
    expect(probeTargetKey(first)).toBe(expected);
    expect(probeTargetKey(second)).toBe(expected);
    expect(uniqueProbeKeys([first, second], 2)).toBeUndefined();
    const targets = [first, second].map((target) => ({ target, ping: 10, loss: 0 }));
    expect(isTCPProbeBatch({ sampled_at: '2026-10-01T00:00:00Z', targets })).toBe(false);
    expect(
      isTelemetrySettings({
        revision: 1,
        collection_seconds: 30,
        http_report_seconds: 60,
        wss_report_seconds: 2,
        connection_mode: 'auto_http_wss',
        tcp_probe: { targets: [first, second], use_global: false },
      }),
    ).toBe(false);
  },
);

it('keeps distinct ports, methods and legitimate single label hosts separate', () => {
  const targets = ['ICMP:443', 'icmp:443', 'icmp:host', 'host:443', 'Host:65535'];
  expect(uniqueProbeKeys(targets, 5)?.size).toBe(5);
  expect(uniqueProbeKeys(targets, 4)).toBeUndefined();
});

it.each([
  null,
  '',
  'test',
  'icmp:',
  'icmp:host:443',
  'icmp:[2001:db8::1]',
  'icmp:bad..name',
  'icmp:-host',
  'icmp:host-',
  'icmp:a_b',
  'icmp:中文',
  'icmp:a/b',
  'icmp:0.0.0.0',
  'icmp:224.0.0.1',
  '224.0.0.1:443',
  '[::]:80',
  'icmp:ff01::1',
  '[::ffff:0:0]:1',
  '[::ffff:e000:0001]:80',
  '[fe80::1%eth0]:80',
  'host:0',
  'host:65536',
  'host:1e2',
  'host:1.5',
  'host:-1',
  'host:',
  'host: 443',
  'host:443\n',
  '2001:db8::1:443',
  'https://example.com:443',
  'user@host:443',
  `icmp:${'x'.repeat(64)}`,
])('rejects invalid wire target %s', (target) => {
  expect(probeTargetKey(target)).toBeUndefined();
  expect(uniqueProbeKeys([target], 1)).toBeUndefined();
});
