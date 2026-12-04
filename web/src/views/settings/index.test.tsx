import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router';
import { describe, expect, it, vi } from 'vitest';
import SettingsPage from './index';

vi.mock('react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('react-router')>();
  return {
    ...actual,
    Navigate: ({ to, replace }: { to: string; replace?: boolean }) => (
      <div data-redirect-to={to} data-replace={replace ? 'true' : 'false'} />
    ),
  };
});

vi.mock('./components/GeneralSettings', () => ({ default: () => <p>通用面板内容</p> }));
vi.mock('./components/SecuritySettings', () => ({ default: () => <p>安全面板内容</p> }));
vi.mock('./components/SessionHistory', () => ({ default: () => <p>会话面板内容</p> }));
vi.mock('./components/BackupSettings', () => ({ default: () => <p>备份面板内容</p> }));

describe('settings deep links', () => {
  it.each([
    ['/settings?tab=tokens', '通用面板内容'],
    ['/settings?tab=security', '安全面板内容'],
    ['/settings?tab=sessions', '会话面板内容'],
    ['/settings?tab=backups', '备份面板内容'],
    ['/settings', '通用面板内容'],
    ['/settings?tab=invalid', '通用面板内容'],
  ])('opens the requested panel for %s', (url, content) => {
    const html = renderToStaticMarkup(
      <MemoryRouter initialEntries={[url]}>
        <SettingsPage />
      </MemoryRouter>,
    );
    expect(html).toContain(content);
    for (const other of ['通用面板内容', '安全面板内容', '备份面板内容']) {
      if (other !== content) expect(html).not.toContain(other);
    }
  });

  it('redirects legacy public-status tab to /nodes/public-status', () => {
    const html = renderToStaticMarkup(
      <MemoryRouter initialEntries={['/settings?tab=public-status']}>
        <SettingsPage />
      </MemoryRouter>,
    );
    expect(html).toContain('data-redirect-to="/nodes/public-status"');
    expect(html).toContain('data-replace="true"');
    expect(html).not.toContain('通用面板内容');
  });
});
