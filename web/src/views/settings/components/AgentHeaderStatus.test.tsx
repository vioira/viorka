import { renderToStaticMarkup } from 'react-dom/server';
import { expect, it } from 'vitest';
import type { AgentHeaderPolicy } from '@/api/agent-user-agent';
import AgentHeaderStatus from './AgentHeaderStatus';

const policy: AgentHeaderPolicy = {
  revision: 3,
  mode: 'observe',
  phase: 'stable',
  configured: true,
  requests: { http: 7, http_mismatch: 3, wss: 5, wss_mismatch: 4 },
  stats: {
    total: 2,
    current: 1,
    secondary: 0,
    mismatch: 1,
    unseen: 0,
    unsupported: 1,
    failed: 0,
    attention: [
      {
        id: 'node',
        name: '<edge>',
        match: 'mismatch',
        delivery: 'unsupported',
        checked_at: '2026-01-01T00:00:00Z',
      },
    ],
  },
};

it('distinguishes authenticated nodes from origin attempts without exposing untrusted markup', () => {
  const html = renderToStaticMarkup(<AgentHeaderStatus policy={policy} />);
  expect(html).toContain('已注册');
  expect(html).toContain('7 次 HTTP');
  expect(html).toContain('5 次 WSS');
  expect(html).toContain('需升级 Agent');
  expect(html).toContain('&lt;edge&gt;');
  expect(html).not.toContain('旧 UA');
});

it.each([
  ['prepared', '待切换 UA'],
  ['rotating', '旧 UA'],
] as const)('labels the secondary header in %s', (phase, label) => {
  const html = renderToStaticMarkup(<AgentHeaderStatus policy={{ ...policy, phase }} />);
  expect(html).toContain(label);
});
