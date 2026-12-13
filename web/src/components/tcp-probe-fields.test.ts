import { expect, it } from 'vitest';
import { probeAddress, probePortMeta, tcpProbeConfig, tcpProbeRows } from './tcp-probe-fields';

it('matches display selections by method and normalized address and retains the source order', () => {
  const targets = [
    'Edge.Example.:00443',
    'icmp:EDGE.example.',
    '[2001:db8::1]:80',
    'icmp:192.0.2.1',
  ];
  const names = ['首选', '', '备用', '映射'];
  const rows = tcpProbeRows(targets, names, [
    'icmp:::ffff:c000:201',
    '[2001:0db8:0:0:0:0:0:1]:080',
    'edge.example:443',
  ]);
  expect(rows.map((row) => row.selected)).toEqual([true, false, true, true]);
  expect(rows.filter((row) => row.selected).map(probeAddress)).toEqual([
    targets[0],
    targets[2],
    targets[3],
  ]);
  expect(tcpProbeConfig(rows)).toEqual({ targets, names });
  expect(tcpProbeRows(targets, names, []).some((row) => row.selected)).toBe(false);
  expect(tcpProbeRows(targets, names, null).map((row) => row.selected)).toEqual([
    true,
    true,
    true,
    false,
  ]);
});

it('retains distinct TCP ports and optional-port source addresses for projection on the node', () => {
  const rows = tcpProbeRows(['icmp:host', 'HOST.:443', 'host:80', 'icmp:2001:db8::1']);
  rows[0].name = ' 首选 ';
  rows[3].target = ' 2001:db8::1 ';
  expect(tcpProbeConfig(rows)).toEqual({
    targets: ['icmp:host', 'HOST.:443', 'host:80', 'icmp:2001:db8::1'],
    names: ['首选', '', '', ''],
  });
});

it.each([
  ['Example.com:443', 'example.COM.:0443'],
  ['icmp:Example.com', 'icmp:example.com.'],
  ['[2001:db8:0:0::1]:443', '[2001:DB8::1]:443'],
  ['icmp:192.0.2.1', 'icmp:::ffff:192.0.2.1'],
])('rejects equivalent rows %s and %s before saving', (first, second) => {
  expect(() => tcpProbeConfig(tcpProbeRows([first, second]))).toThrow('目标 2 与目标 1 重复');
});

it.each(['::', '224.0.0.1:80', 'host:0', 'host:65536', 'bad host:443', 'host:80:443', '[::1]'])(
  'marks %s invalid consistently in the input and submit handlers',
  (target) => {
    const rows = tcpProbeRows([target]);
    expect(probePortMeta(target).kind).toBe('invalid');
    expect(() => tcpProbeConfig(rows)).toThrow('目标 1');
  },
);
