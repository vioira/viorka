import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import type { RecoveryStatus } from '@/api/subscriptions';
import RecoveryEndpoints from './RecoveryEndpoints';

const baseEngine: RecoveryStatus = {
  changes: [],
  engine_id: 'eng-1',
  engine_name: 'sing-box',
  node_id: 'node-1',
  node_name: 'SG-Edge-01',
  node_public_host: 'sg.example.net',
  node_state: 'online',
  runtime_status: 'running',
  state: 'matched',
  task_id: '',
  task_state: 'succeeded',
  error_code: '',
  observed_revision: 5,
  draft_needs_review: false,
  services: [
    {
      id: 'svc-confirmed',
      name: 'SG-Confirmed',
      listen_port: 8443,
      public_host: 'sg.example.net',
      public_port: 443,
      change: 'unchanged',
      credentials_changed: false,
      confirmed: true,
      enabled: true,
    },
    {
      id: 'svc-ready',
      name: 'SG-Ready-Quick',
      listen_port: 9443,
      public_host: 'sg-nat.example.net',
      public_port: 10443,
      change: 'changed',
      credentials_changed: true,
      confirmed: false,
      enabled: true,
    },
    {
      id: 'svc-unconfigured',
      name: 'SG-Unconfigured',
      listen_port: 10443,
      public_host: '',
      public_port: 0,
      change: 'added',
      credentials_changed: false,
      confirmed: false,
      enabled: true,
    },
  ],
};

describe('RecoveryEndpoints', () => {
  it('prioritizes unconfirmed services and exposes quick confirm for saved endpoints', () => {
    const html = renderToStaticMarkup(
      <RecoveryEndpoints stepNumber={2} engine={baseEngine} onConfirmEndpoint={async () => true} />,
    );

    expect(html).toContain('已确认 1 / 3');
    expect(html).toContain('确认当前入口');
    expect(html).toContain('配置并确认入口');
    expect(html).toContain('凭证已变化');
    expect(html).toContain('默认建议 sg.example.net:10443');
    expect(html.indexOf('SG-Ready-Quick')).toBeLessThan(html.indexOf('SG-Confirmed'));
  });

  it('shows waiting status when engine config is not yet matched', () => {
    const html = renderToStaticMarkup(
      <RecoveryEndpoints
        stepNumber={2}
        engine={{ ...baseEngine, state: 'pending', task_state: '' }}
        onConfirmEndpoint={async () => true}
      />,
    );

    expect(html).toContain('等待配置核对');
    expect(html).not.toContain('确认当前入口');
    expect(html).not.toContain('配置并确认入口');
  });
});
