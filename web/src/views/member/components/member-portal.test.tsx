import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it, vi } from 'vitest';
import type { MemberPortal } from '@/api/members';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import { subscriptionAvailability } from '../portal-utils';
import QuotaCockpitCard from './QuotaCockpitCard';
import ServiceDirectoryCard from './ServiceDirectoryCard';
import SubscriptionImportCard from './SubscriptionImportCard';

function makePortal(overrides: Partial<MemberPortal> = {}): MemberPortal {
  return {
    username: 'sfa',
    server_time: '2026-12-08T07:10:00Z',
    version: 1,
    subscription_quota: {
      limit_bytes: 500 * 1024 * 1024 * 1024,
      used_bytes: 100 * 1024 * 1024 * 1024,
      reset_day: 1,
      expires_at: '',
      status: 'active',
    },
    relay_quota: {
      limit_bytes: 200 * 1024 * 1024 * 1024,
      used_bytes: 0,
      reset_day: 1,
      expires_at: '',
      status: 'active',
    },
    relay_route_ids: [],
    relay_routes: [],
    subscription: {
      id: 'sub-1',
      name: '主力订阅',
      url: 'https://panel.example/api/v1/subscription-links/22ff3443ebb9a10c849f710d66aa8e21b7c3e4d5f60192837465abcd1234ef56',
      format_urls: {
        mihomo:
          'https://panel.example/api/v1/subscription-links/22ff3443ebb9a10c849f710d66aa8e21b7c3e4d5f60192837465abcd1234ef56?format=mihomo',
        'quantumult-x':
          'https://panel.example/api/v1/subscription-links/22ff3443ebb9a10c849f710d66aa8e21b7c3e4d5f60192837465abcd1234ef56?format=quantumult-x',
      },
      services: [
        {
          id: 'svc-1',
          engine_id: 'eng-1',
          name: 'Tokyo VLESS',
          node_name: 'jp-tyo-01',
          node_country_code: 'JP',
          engine: 'xray',
          protocol: 'vless',
          public_host: '13.114.88.21',
          public_port: 443,
          used_bytes: 60 * 1024 * 1024 * 1024,
          status: 'available',
          incompatible_formats: [],
          meter_sampled_at: '2026-12-08T07:08:00Z',
        },
        {
          id: 'svc-2',
          engine_id: 'eng-2',
          name: 'SG Hysteria2',
          node_name: 'sg-sin-01',
          node_country_code: 'SG',
          engine: 'sing-box',
          protocol: 'hysteria2',
          public_host: '47.74.192.18',
          public_port: 8443,
          used_bytes: 40 * 1024 * 1024 * 1024,
          status: 'available',
          incompatible_formats: ['quantumult-x'],
          sing_box_min_version: '1.12',
        },
      ],
    },
    ...overrides,
  };
}

describe('member portal redesigned components', () => {
  it('hides unused relay quota switcher when no exclusive relays are assigned', () => {
    const readTraffic = vi.fn();
    const html = renderToStaticMarkup(
      <QuotaCockpitCard data={makePortal()} readTraffic={readTraffic} onAccessLost={vi.fn()} />,
    );
    expect(html).toContain('查看流量，订阅额度');
    expect(readTraffic).not.toHaveBeenCalled();
    expect(html).toContain('订阅额度');
    expect(html).toContain('剩余 400 GB');
    expect(html).toContain('400 GB');
    expect(html).toContain('主要消耗分布');
    expect(html).not.toContain('独享中转');
  });

  it('shows relay quota switcher when exclusive relays exist', () => {
    const portal = makePortal({
      relay_routes: [
        {
          id: 'rel-1',
          name: '广港专线',
          node_name: '广州入口',
          node_country_code: 'CN',
          landing_name: 'Tokyo VLESS',
          landing_country_code: 'JP',
          protocol: 'vless',
          public_host: 'gz.example',
          public_port: 24443,
          status: 'available',
          connection_engine_id: 'eng-realm',
        },
      ],
    });
    const html = renderToStaticMarkup(
      <QuotaCockpitCard data={portal} readTraffic={vi.fn()} onAccessLost={vi.fn()} />,
    );
    expect(html).toContain('订阅额度');
    expect(html).toContain('独享中转');
  });

  it('renders deep-link primary action and compatibility warning for specific format', () => {
    const portal = makePortal();
    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <SubscriptionImportCard
          data={portal}
          availability={subscriptionAvailability(portal, 'quantumult-x')}
          onSelectFormat={() => {}}
        />
      </ToastStackProvider>,
    );
    expect(html).toContain('一键导入到 Quantumult X');
    expect(html).toContain('1/2 节点兼容');
    expect(html).toContain('22ff3443••••••••34ef56');
  });

  it('explains how a version-limited sing-box subscription negotiates the core version', () => {
    const portal = makePortal();
    const sub = portal.subscription;
    if (!sub) throw new Error('fixture needs a subscription');
    sub.format_urls = { ...sub.format_urls, 'sing-box': `${sub.url}?format=sing-box` };
    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <SubscriptionImportCard
          data={portal}
          availability={subscriptionAvailability(portal, 'sing-box')}
          onSelectFormat={() => {}}
        />
      </ToastStackProvider>,
    );
    expect(html).toContain('按内核版本导出');
    expect(html).toContain('User-Agent');
    expect(html).toContain('client_version=实际内核版本');
    expect(html).not.toContain('全部 2 个可导出节点兼容');
  });

  it('renders protocol badges, incompatibility tag, and relay path in service directory', () => {
    const portal = makePortal({
      relay_routes: [
        {
          id: 'rel-1',
          name: '广港专线',
          node_name: '广州入口',
          node_country_code: 'CN',
          landing_name: 'Tokyo VLESS',
          landing_country_code: 'JP',
          protocol: 'vless',
          public_host: 'gz.example',
          public_port: 24443,
          status: 'available',
          connection_engine_id: 'eng-realm',
          external_connectivity: 'passed',
          verified_at: '2026-12-08T07:08:00Z',
        },
      ],
    });
    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <ServiceDirectoryCard data={portal} token={'a'.repeat(64)} selectedFormat="quantumult-x" />
      </ToastStackProvider>,
    );
    expect(html).toContain('VLESS REALITY');
    expect(html).toContain('Hysteria2');
    expect(html).toContain('Quantumult X 不支持');
    expect(html).toContain('独享中转');
    expect(html).toContain('广州入口');
    expect(html).toContain('gz.example:24443');
    expect(html).toContain('公网 TCP 建连通过');
    expect(html).toContain('公网连通性未验证');
    expect(html).toContain('可导出');
    expect(html).toContain('按地区筛选节点');
    expect(html).toContain('全部地区');
  });

  it('uses the same region names for directory filters and standalone flags', () => {
    const portal = makePortal();
    if (!portal.subscription) throw new Error('missing subscription');
    const [first, second] = portal.subscription.services;
    first.node_country_code = 'TW';
    second.node_country_code = 'HK';
    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <ServiceDirectoryCard data={portal} token={'a'.repeat(64)} selectedFormat="auto" />
      </ToastStackProvider>,
    );
    for (const name of ['中国台湾', '中国香港']) {
      expect(html).toContain(`>${name}</span>`);
      expect(html).toContain(`alt="${name}"`);
      expect(html).toContain(`title="${name}"`);
    }
  });

  it('shows the failed transport check for a selected Realm route without offering credentials', () => {
    const portal = makePortal();
    if (!portal.subscription) throw new Error('missing subscription');
    portal.subscription.services = [
      {
        id: 'r1',
        engine_id: 'realm',
        entry_type: 'relay',
        name: '移动入口',
        node_name: '广州',
        landing_name: '东京',
        public_host: 'gz.example',
        public_port: 24443,
        protocol: 'tuic',
        status: 'unavailable',
        reason: 'public_failed',
        external_connectivity: 'failed',
        probe_detail: 'timeout',
      },
    ];
    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <ServiceDirectoryCard data={portal} token={'a'.repeat(64)} selectedFormat="auto" />
      </ToastStackProvider>,
    );
    expect(html).toContain('移动入口');
    expect(html).toContain('gz.example:24443');
    expect(html).toContain('Realm 中转');
    expect(html).toContain('公网 QUIC 响应检测失败');
    expect(html).toContain('公网入口检测超时');
    expect(html).toContain('不可导出');
    expect(html).not.toContain('复制链接');
  });

  it('places UA-recommended client format first with badge', () => {
    const portal = makePortal();
    if (!portal.subscription) throw new Error('fixture needs subscription');
    portal.subscription.format_urls = {
      mihomo: `${portal.subscription.url}?format=mihomo`,
      shadowrocket: `${portal.subscription.url}?format=shadowrocket`,
    };
    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <SubscriptionImportCard
          data={portal}
          availability={subscriptionAvailability(portal, 'shadowrocket')}
          recommendedFormat="shadowrocket"
          onSelectFormat={() => {}}
        />
      </ToastStackProvider>,
    );
    expect(html).toContain('Shadowrocket');
    expect(html).toContain('一键导入到 Shadowrocket');
    expect(html.indexOf('Shadowrocket')).toBeLessThan(html.indexOf('Mihomo'));
  });
});

it('gates both import paths by quota, ready services and format without blocking direct access', () => {
  const data = makePortal();
  const sub = data.subscription;
  if (!sub) throw new Error('fixture needs a subscription');
  data.relay_quota.status = 'exhausted';
  const check = () => subscriptionAvailability(data, 'quantumult-x');
  expect(check()).toMatchObject({ skipped: 1, availableCount: 2, blocked: undefined });
  sub.services = sub.services.slice(1);
  expect(check().blocked?.label).toBe('所选格式无兼容服务');
  expect(subscriptionAvailability(data, 'auto').blocked).toBeUndefined();
  expect(subscriptionAvailability(data, 'mihomo').blocked).toBeUndefined();
  expect(subscriptionAvailability(data, 'mihomo', true).blocked).toBeDefined();
  expect(subscriptionAvailability(data, 'mihomo', false, true).blocked).toBeDefined();
  sub.services = [];
  expect(check().blocked?.label).toBe('暂无可导出服务');
  data.subscription_quota.status = 'exhausted';
  expect(check().blocked?.label).toBe('订阅额度已用尽');
  expect(Boolean(check().activeUrl)).toBe(true);
  data.subscription_quota.status = 'expired';
  expect(check().blocked?.label).toBe('订阅已到期');
  sub.revoked = true;
  expect(Boolean(check().activeUrl)).toBe(false);
});
