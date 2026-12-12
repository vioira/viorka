import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router';
import { describe, expect, it, vi } from 'vitest';
import type { Session } from '@/api/auth';
import type { Account } from '@/api/users';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import RolePermissions from './components/RolePermissions';
import UsersPage from './index';
import { filterAccounts, formatUtcTimestamp, summarizeAccounts } from './roles';

const adminSession: Session = {
  user: { id: 'admin-1', username: 'root-admin', role: 'admin' },
  csrf_token: 'csrf-token',
  expires_at: '2026-12-10T00:00:00Z',
};

const operatorSession: Session = {
  user: { id: 'op-1', username: 'ops-lin', role: 'operator' },
  csrf_token: 'csrf-token',
  expires_at: '2026-12-10T00:00:00Z',
};

let currentSession: Session = adminSession;

vi.mock('react-router', async () => {
  const actual = await vi.importActual('react-router');
  return {
    ...actual,
    useOutletContext: () => currentSession,
  };
});

function renderUsersPage(session: Session) {
  currentSession = session;
  return renderToStaticMarkup(
    <MemoryRouter>
      <ToastStackProvider>
        <UsersPage />
      </ToastStackProvider>
    </MemoryRouter>,
  );
}

const sampleAccounts: Account[] = [
  {
    id: 'admin-1',
    username: 'root-admin',
    email: 'admin@example.com',
    role: 'admin',
    status: 'active',
  },
  {
    id: 'op-1',
    username: 'ops-lin',
    email: 'lin@example.com',
    role: 'operator',
    status: 'active',
  },
  {
    id: 'viewer-1',
    username: 'auditor-mei',
    email: 'mei@example.com',
    role: 'viewer',
    status: 'active',
  },
  {
    id: 'inv-1',
    username: 'ops-new',
    email: 'new@example.com',
    role: 'operator',
    status: 'invited',
    expires_at: '2026-12-05T08:30:00Z',
  },
];

describe('users role & filter helpers', () => {
  it('summarizes counts by role, pending invitations, and active admins', () => {
    expect(summarizeAccounts(sampleAccounts)).toEqual({
      total: 4,
      admin: 1,
      operator: 2,
      viewer: 1,
      invited: 1,
      activeAdmins: 1,
    });
  });

  it('filters accounts by lens and username or email query', () => {
    expect(filterAccounts(sampleAccounts, 'all', '').map((a) => a.id)).toEqual([
      'admin-1',
      'op-1',
      'viewer-1',
      'inv-1',
    ]);
    expect(filterAccounts(sampleAccounts, 'operator', '').map((a) => a.id)).toEqual([
      'op-1',
      'inv-1',
    ]);
    expect(filterAccounts(sampleAccounts, 'invited', '').map((a) => a.id)).toEqual(['inv-1']);
    expect(filterAccounts(sampleAccounts, 'all', 'MEI@EXAMPLE').map((a) => a.id)).toEqual([
      'viewer-1',
    ]);
    expect(filterAccounts(sampleAccounts, 'operator', 'new').map((a) => a.id)).toEqual(['inv-1']);
  });

  it('formats valid UTC timestamps safely and keeps invalid values intact', () => {
    expect(formatUtcTimestamp('2026-12-05T08:30:00Z')).toBe('2026-12-05 08:30');
    expect(formatUtcTimestamp('not-a-date')).toBe('not-a-date');
  });
});

describe('UsersPage', () => {
  it('renders lens strip, search toolbar, table columns, and role permissions for admin', () => {
    const html = renderUsersPage(adminSession);
    expect(html).toContain('全部成员');
    expect(html).toContain('待接受邀请');
    expect(html).toContain('搜索用户名或邮箱');
    expect(html).toContain('aria-label="刷新列表"');
    expect(html).not.toContain('>刷新列表<');
    expect(html).toContain('邀请用户');
    expect(html).toContain('成员');
    expect(html).toContain('角色');
    expect(html).toContain('状态');
    expect(html).toContain('操作');
    expect(html).toContain('角色权限');
    expect(html).toContain('前往订阅工作台');
    expect(html).not.toContain('·');
    expect(html).not.toContain('—');
  });

  it('renders forbidden state and current role highlight for non-admin accounts', () => {
    const html = renderUsersPage(operatorSession);
    expect(html).toContain('需要管理员权限');
    expect(html).toContain('ops-lin');
    expect(html).toContain('角色权限');
    expect(html).toContain('当前角色');
    expect(html).not.toContain('邀请用户');
    expect(html).not.toContain('前往订阅工作台');
    expect(html).not.toContain('·');
  });

  it('renders single-page role member counts when loaded', () => {
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <RolePermissions
          isAdmin
          currentRole="admin"
          summary={summarizeAccounts(sampleAccounts)}
          countsLoaded
        />
      </MemoryRouter>,
    );
    expect(html).toContain('1 位');
    expect(html).toContain('2 位');
    expect(html).toContain('前往订阅工作台');
  });
});
