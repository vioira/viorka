import { renderToStaticMarkup } from 'react-dom/server';
import { createMemoryRouter, RouterProvider } from 'react-router';
import { describe, expect, it } from 'vitest';
import {
  CommandPalette as ArcCommandPalette,
  matchesCommandQuery,
} from '@/components/arc/command-palette/command-palette';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import CommandPalette, {
  entityToCommand,
  getLocalCommands,
  getVisibleScopes,
  scopeForPath,
} from './CommandPalette';

describe('console command palette', () => {
  it('gates member scope and privileged commands by role', () => {
    expect(getVisibleScopes('admin', []).map((s) => s.id)).toContain('member');
    expect(getVisibleScopes('operator', []).map((s) => s.id)).not.toContain('member');
    expect(getVisibleScopes('viewer', []).map((s) => s.id)).not.toContain('member');

    const adminLabels = getLocalCommands('admin').map((c) => c.label);
    const operatorLabels = getLocalCommands('operator').map((c) => c.label);
    const viewerLabels = getLocalCommands('viewer').map((c) => c.label);

    expect(adminLabels).toContain('审计日志');
    expect(adminLabels).toContain('通知与告警');
    expect(adminLabels).toContain('新建配置模板');
    expect(adminLabels).toContain('添加节点');
    expect(adminLabels).toContain('公开状态页编排');
    expect(adminLabels).toContain('上传集中证书');
    expect(adminLabels).toContain('切换浅色 / 深色模式');
    expect(adminLabels).toContain('切换主题调色板');
    expect(adminLabels).toContain('修改当前账号密码');

    expect(operatorLabels).not.toContain('审计日志');
    expect(operatorLabels).not.toContain('通知与告警');
    expect(operatorLabels).not.toContain('添加节点');
    expect(operatorLabels).not.toContain('上传集中证书');
    expect(operatorLabels).toContain('创建中转线路');
    expect(operatorLabels).toContain('新建协议配置');
    expect(operatorLabels).toContain('新建出口配置');
    expect(operatorLabels).toContain('恢复核对');

    expect(viewerLabels).not.toContain('创建中转线路');
    expect(viewerLabels).not.toContain('新建协议配置');
    expect(viewerLabels).not.toContain('恢复核对');
    expect(viewerLabels).toContain('打开公开状态页');
    expect(viewerLabels).toContain('修改当前账号密码');
    expect(viewerLabels).toContain('管理通行密钥');
  });

  it('places pages and actions into usable resource scopes before typing', () => {
    const scopes = getVisibleScopes('admin', getLocalCommands('admin'));
    const ids = (scope: string) => scopes.find((s) => s.id === scope)?.items.map((item) => item.id);
    expect(ids('node')).toContain('action-add-node');
    expect(ids('service')).toContain('nav-proxy-services');
    expect(ids('relay')).toContain('action-create-relay');
    expect(ids('preset')).toContain('action-create-preset');
    expect(ids('outbound')).toContain('action-create-outbound');
    expect(ids('certificate')).toContain('action-upload-certificate');
    expect(ids('template')).toContain('action-create-template');
    expect(ids('rule')).toContain('nav-subscription-rules');
    expect(ids('member')).toContain('nav-subscriptions');
    expect(ids('general')).toEqual(expect.arrayContaining(['nav-tasks', 'action-toggle-theme']));

    for (const role of ['admin', 'operator', 'viewer'] as const) {
      const [all, ...categories] = getVisibleScopes(role, getLocalCommands(role));
      expect(categories.every((category) => category.items.length > 0)).toBe(true);
      expect(
        categories.flatMap((category) => category.items.map((item) => item.id)).sort(),
      ).toEqual(all.items.map((item) => item.id).sort());
    }
  });

  it('groups history destinations and matched resources with their local commands', () => {
    expect(scopeForPath('/nodes/hk?tab=metrics', 'admin')).toBe('node');
    expect(scopeForPath('/proxy/protocol-presets/id/edit?q=a', 'operator')).toBe('preset');
    expect(scopeForPath('/subscriptions/members/id', 'admin')).toBe('member');
    expect(scopeForPath('/subscriptions/', 'viewer')).toBe('rule');
    expect(scopeForPath('/operations/audit-logs?kind=user', 'admin')).toBe('general');
    const local = getLocalCommands('admin').filter((item) => matchesCommandQuery(item, '中转'));
    const remote = entityToCommand({ kind: 'relay', id: 'hk', name: '香港中转', detail: '' });
    const relay = getVisibleScopes('admin', [remote, ...local]).find((s) => s.id === 'relay');
    expect(relay?.items.map((item) => item.id)).toEqual([
      remote.id,
      'action-create-relay',
      'nav-proxy-relays',
    ]);
  });

  it('matches Chinese substrings, English keywords, and skipFilter remote items', () => {
    const commands = getLocalCommands('admin');
    const byLabel = (label: string) => {
      const found = commands.find((c) => c.label === label);
      if (!found) throw new Error(`missing command: ${label}`);
      return found;
    };

    expect(matchesCommandQuery(byLabel('中转线路'), '线路')).toBe(true);
    expect(matchesCommandQuery(byLabel('审计日志'), '日志')).toBe(true);
    expect(matchesCommandQuery(byLabel('配置模板'), '模板')).toBe(true);
    expect(matchesCommandQuery(byLabel('管理通行密钥'), 'passkey')).toBe(true);
    expect(matchesCommandQuery(byLabel('代理服务'), 'vless')).toBe(true);
    expect(matchesCommandQuery(byLabel('中转线路'), '代理 中转')).toBe(true);
    expect(matchesCommandQuery(byLabel('中转线路'), '不存在的关键词')).toBe(false);

    const remote = entityToCommand({
      kind: 'node',
      id: 'hk-1',
      name: '香港 BGP',
      detail: 'VPS',
    });
    expect(remote.skipFilter).toBe(true);
    expect(matchesCommandQuery(remote, 'hk-1')).toBe(true);
  });

  it('maps remote entities to grouped commands with encoded destinations', () => {
    expect(
      entityToCommand({ kind: 'node', id: 'hk/01', name: '香港节点', detail: 'VPS' }),
    ).toMatchObject({
      group: '节点',
      scope: 'node',
      path: '/nodes/hk%2F01',
      description: 'VPS',
    });
    expect(
      entityToCommand({
        kind: 'service',
        id: 'eng-1/svc-1',
        name: 'VLESS 主线',
        detail: '香港节点 / sing-box',
      }),
    ).toMatchObject({
      group: '代理服务',
      scope: 'service',
      path: '/proxy/services?service=eng-1%2Fsvc-1',
      description: '香港节点 / sing-box',
    });
    expect(
      entityToCommand({ kind: 'relay', id: 'rel-1', name: '深港专线', detail: '深圳入口' }),
    ).toMatchObject({
      group: '中转线路',
      scope: 'relay',
      path: '/proxy/relays?route=rel-1',
    });
    expect(entityToCommand({ kind: 'member', id: 'u-1', name: 'alice', detail: '' })).toMatchObject(
      {
        group: '订阅成员',
        scope: 'member',
        path: '/subscriptions/members/u-1',
        description: '订阅成员',
      },
    );
  });

  it('renders Arc CommandPalette groups, match highlights, slots, and custom empty state', () => {
    const items = getLocalCommands('admin');
    const matchedHtml = renderToStaticMarkup(
      <ArcCommandPalette
        items={items}
        query="线路"
        showGroupCounts
        preserveGroupOrder
        showShortcutBadge={false}
        captureShortcut={false}
        animateEntry={false}
        headerExtra={<div data-slot="scopes">范围条</div>}
        statusBar={<div data-slot="status">正在检索</div>}
        footer={<div data-slot="footer">共 2 项</div>}
      />,
    );

    expect(matchedHtml).toContain('data-slot="scopes"');
    expect(matchedHtml).toContain('data-slot="status"');
    expect(matchedHtml).toContain('data-slot="footer"');
    expect(matchedHtml).toContain('<mark');
    expect(matchedHtml).toContain('>线路</mark>');
    const plainText = matchedHtml.replace(/<[^>]+>/g, '');
    expect(plainText).toContain('创建中转线路');
    expect(plainText).toContain('中转线路');

    const emptyHtml = renderToStaticMarkup(
      <ArcCommandPalette
        items={items}
        query="completely-missing-xyz"
        captureShortcut={false}
        animateEntry={false}
        renderEmpty={(q) => <div data-empty-query={q}>自定义空态</div>}
      />,
    );
    expect(emptyHtml).toContain('data-empty-query="completely-missing-xyz"');
    expect(emptyHtml).toContain('自定义空态');
  });

  it('renders accessible header trigger button for console search', () => {
    const adminRole = 'admin' as const;
    const router = createMemoryRouter(
      [{ path: '/', element: <CommandPalette owner="test" role={adminRole} /> }],
      {
        initialEntries: ['/'],
      },
    );
    try {
      const markup = renderToStaticMarkup(
        <ToastStackProvider>
          <RouterProvider router={router} />
        </ToastStackProvider>,
      );
      expect(markup).toContain('aria-label="搜索控制台"');
      expect(markup).toContain('aria-haspopup="dialog"');
      expect(markup).toContain('aria-keyshortcuts="Control+k Meta+k"');
      expect(markup).toContain('搜索控制台');
      const kbdTag = markup.match(/<kbd[^>]*>/)?.[0] ?? '';
      expect(kbdTag).toContain('hidden lg:inline-flex');
      expect(kbdTag).not.toMatch(/(^|[\s"])inline-flex(\s|")/);
    } finally {
      router.dispose();
    }
  });
});
