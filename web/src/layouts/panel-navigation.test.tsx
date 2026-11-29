import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { isManagementPath, MobileDock, MobileNavigation } from './PanelNavigation';

const noop = async () => {};

function dock(pathname: string, menuOpen = false) {
  return renderToStaticMarkup(
    <MobileDock pathname={pathname} menuOpen={menuOpen} onNavigate={noop} onOpenMenu={noop} />,
  );
}

function dockButton(markup: string, label: string) {
  return markup.match(new RegExp(`<button[^>]+aria-label="${label}"[^>]*>`))?.[0];
}

const primary = ['/', '/nodes', '/nodes/hk-1', '/proxy/services', '/subscriptions'];
const management = ['/operations/tasks', '/users', '/notification-settings', '/settings'];

describe('mobile navigation', () => {
  it.each(primary)('does not mark %s as a management path', (path) => {
    expect(isManagementPath(path)).toBe(false);
  });

  it.each(management)('marks %s as a management path', (path) => {
    expect(isManagementPath(path)).toBe(true);
  });

  it('has five labeled buttons and marks Nodes active on nested routes', () => {
    const markup = dock('/nodes/hk-1');
    expect(markup.match(/<button\b/g)).toHaveLength(5);
    for (const label of ['总览', '节点', '代理', '订阅', '更多']) {
      expect(dockButton(markup, label)).toBeDefined();
    }
    expect(dockButton(markup, '节点')).toContain('data-active="true"');
    expect(dockButton(markup, '节点')).toContain('aria-current="page"');
    expect(dockButton(markup, '更多')).toContain('aria-expanded="false"');
  });

  it('marks More active on management routes without claiming it is a page', () => {
    const markup = dock('/operations/tasks', true);
    const more = dockButton(markup, '更多，当前在管理页面');
    expect(more).toContain('data-active="true"');
    expect(more).toContain('aria-current="true"');
    expect(more).toContain('aria-haspopup="dialog"');
    expect(more).toContain('aria-expanded="true"');
    expect(markup).not.toContain('aria-current="page"');
  });

  it('filters administrator navigation and exposes all palettes', () => {
    const admin = renderToStaticMarkup(
      <MobileNavigation admin pathname="/settings" onNavigate={noop} />,
    );
    const viewer = renderToStaticMarkup(
      <MobileNavigation admin={false} pathname="/settings" onNavigate={noop} />,
    );
    expect(admin).toContain('通知与告警');
    expect(viewer).not.toContain('通知与告警');
    expect(viewer).toContain('系统设置');
    expect(viewer).toContain('aria-current="page"');
    for (const label of ['翠脉新生', '钴蓝智控', '鸢尾星云', '北欧岩灰']) {
      expect(viewer).toContain(label);
    }
  });
});
