import { ArrowUpRight } from 'lucide-react';
import { useCallback } from 'react';
import { Link, useOutletContext } from 'react-router';
import type { Session } from '@/api/auth';
import { type Account, listUsers } from '@/api/users';
import DataTable, { type DataColumn } from '@/components/data-table';
import EmptyStates from '@/components/empty-states';
import Pagination from '@/components/pagination';
import { cursorListPageSizes, useCursorList } from '@/hooks/use-cursor-list';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import AccountActions from './components/AccountActions';
import InviteUser from './components/InviteUser';

const roles = { admin: '管理员', operator: '操作员', viewer: '只读', member: '普通用户' };
const permissions = [
  ['管理员 admin', '管理团队角色、普通订阅用户、注册令牌、系统设置与备份，执行节点操作。'],
  ['操作员 operator', '按节点授权查看与管理代理引擎、分发规则与任务。'],
  ['只读 viewer', '查看节点、任务与监控状态，不能执行变更操作。'],
  ['普通用户 member', '在“订阅用户”工作台统一管理，登录自助门户查看个人订阅与双额度。'],
];
export default function UsersPage() {
  const session = useOutletContext<Session>();
  const admin = session.user.role === 'admin';
  const fetchItems = useCallback(
    async (after: string, signal: AbortSignal, limit: number) =>
      (await listUsers(after, signal, limit)).items,
    [],
  );
  const accounts = useCursorList({
    enabled: admin,
    fetchItems,
    defaultPageSize: 50,
    errorMessage: '无法读取用户，请重试。',
  });
  const [, setNotice] = useToastFeedback('success');
  const refreshAfterChange = async () => {
    if (await accounts.refresh()) setNotice('团队成员列表已更新。');
  };
  const columns: DataColumn<Account>[] = [
    {
      key: 'username',
      label: '用户',
      render: (_, row) => <span className="break-all font-medium">{row.username}</span>,
    },
    {
      key: 'email',
      label: '邮箱',
      render: (_, row) => (
        <span className="break-all text-text-secondary">{row.email || '未设置'}</span>
      ),
    },
    { key: 'role', label: '角色', render: (_, row) => roles[row.role] },
    {
      key: 'status',
      label: '状态',
      render: (_, row) =>
        row.status === 'invited'
          ? '邀请待接受'
          : row.id === session.user.id
            ? '当前会话'
            : '已启用',
    },
    {
      key: 'actions',
      label: '操作',
      sortable: false,
      render: (_, row) => (
        <AccountActions account={row} session={session} onChange={refreshAfterChange} />
      ),
    },
  ];
  return (
    <>
      <div className="flex flex-wrap items-center justify-between gap-4">
        {admin ? (
          <Link
            to="/subscriptions"
            className="inline-flex items-center gap-1 text-(length:--text-sm) font-medium text-accent hover:underline"
          >
            前往订阅工作台
            <ArrowUpRight size={15} strokeWidth={1.75} aria-hidden="true" />
          </Link>
        ) : (
          <span />
        )}
        {admin && <InviteUser session={session} onCreated={refreshAfterChange} />}
      </div>
      <section aria-label="团队成员列表" className="v-card">
        {admin ? (
          <>
            <DataTable
              loaded={accounts.loaded}
              rows={accounts.items}
              columns={columns}
              rowKey="id"
              caption="团队成员列表"
              loading={accounts.loading}
              error={accounts.error}
              onRetry={accounts.retry}
              minWidth={640}
            />
            {accounts.loaded && (
              <div className="mt-4">
                <Pagination
                  label="用户分页"
                  page={accounts.page}
                  hasNext={accounts.hasNext}
                  busy={accounts.loading}
                  onPageChange={accounts.goToPage}
                  pageSize={{
                    value: accounts.pageSize,
                    options: cursorListPageSizes,
                    onChange: accounts.changePageSize,
                  }}
                />
              </div>
            )}
          </>
        ) : (
          <EmptyStates
            variant="forbidden"
            title="需要管理员权限"
            description={`当前账号 ${session.user.username} 的角色为${roles[session.user.role]}。`}
          />
        )}
      </section>
      <section aria-labelledby="roles-heading" className="v-card">
        <h2 id="roles-heading" className="v-card-title">
          角色权限
        </h2>
        <p className="v-card-description">角色权限作用于当前实例。</p>
        <dl className="mt-4 divide-y-[1px] divide-border">
          {permissions.map(([role, description]) => (
            <div key={role} className="grid gap-2 py-5 sm:grid-cols-[12rem_1fr]">
              <dt className="font-medium">{role}</dt>
              <dd className="text-text-secondary">{description}</dd>
            </div>
          ))}
        </dl>
      </section>
    </>
  );
}
