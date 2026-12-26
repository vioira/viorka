import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter, Outlet, Route, Routes } from 'react-router';
import { expect, it } from 'vitest';
import type { Session } from '@/api/auth';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import { TooltipProvider } from '@/components/arc/tooltip/tooltip';
import SettingsPage from './index';

it.each(['admin', 'operator', 'viewer'] as const)(
  'renders the Agent User-Agent section only for administrators on the security tab (%s)',
  (role) => {
    const session: Session = {
      user: { id: 'user', username: 'test', role },
      csrf_token: 'csrf',
      expires_at: '2030-01-01T00:00:00Z',
    };
    const html = renderToStaticMarkup(
      <MemoryRouter initialEntries={['/settings?tab=security']}>
        <TooltipProvider>
          <ToastStackProvider>
            <Routes>
              <Route element={<Outlet context={session} />}>
                <Route path="/settings" element={<SettingsPage />} />
              </Route>
            </Routes>
          </ToastStackProvider>
        </TooltipProvider>
      </MemoryRouter>,
    );
    expect(html).toContain('通行密钥');
    expect(html.includes('节点 User-Agent')).toBe(role === 'admin');
  },
);
