import { ListFilter, RefreshCw } from 'lucide-react';
import { useCallback, useMemo, useRef, useState } from 'react';
import { useOutletContext } from 'react-router';
import type { Session } from '@/api/auth';
import { type Account, listUsers } from '@/api/users';
import { Avatar } from '@/components/arc/avatar/avatar';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { SearchField } from '@/components/arc/search-field/search-field';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { type LensItem, LensStrip } from '@/components/card-kit';
import DataTable, { type DataColumn } from '@/components/data-table';
import EmptyStates from '@/components/empty-states';
import Pagination from '@/components/pagination';
import { cursorListPageSizes, useCursorList } from '@/hooks/use-cursor-list';
import { useDebouncedSearchParam, useQueryChoice } from '@/hooks/use-query-choice';
import { useUrlCursor } from '@/hooks/use-url-cursor';
import InviteUser from './components/InviteUser';
import LocalTimestamp from './components/LocalTimestamp';
import MemberDetailDrawer from './components/MemberDetailDrawer';
import RolePermissions from './components/RolePermissions';
import { filterAccounts, ROLE_DEFINITIONS, summarizeAccounts, type UserLens } from './roles';

export default function UsersPage() {
  const session = useOutletContext<Session>();
  const { toast } = useToastStack();
  const isAdmin = session.user.role === 'admin';
  const urlPage = useUrlCursor(50, cursorListPageSizes);

  const fetchItems = useCallback(
    async (after: string, signal: AbortSignal, limit: number) =>
      (await listUsers(after, signal, limit)).items,
    [],
  );

  const accounts = useCursorList({
    enabled: isAdmin,
    fetchItems,
    defaultPageSize: 50,
    errorMessage: '无法读取团队成员列表，请稍后重试。',
    urlPage,
  });

  const [lens, setLens] = useQueryChoice<UserLens>('lens', 'all', [
    'all',
    'admin',
    'operator',
    'viewer',
    'invited',
  ]);
  const [query, setQuery] = useDebouncedSearchParam('q', 200);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [selectedAccount, setSelectedAccount] = useState<Account | null>(null);
  const lastTriggerRef = useRef<HTMLElement | null>(null);

  const summary = useMemo(() => summarizeAccounts(accounts.items), [accounts.items]);
  const filteredAccounts = useMemo(
    () => filterAccounts(accounts.items, lens, query),
    [accounts.items, lens, query],
  );
  const hasFilter = lens !== 'all' || query.trim() !== '';
  const isMultiPage = accounts.hasPrevious || accounts.hasNext;

  const activeAccount = useMemo(() => {
    if (!selectedAccount) return null;
    return accounts.items.find((item) => item.id === selectedAccount.id) ?? selectedAccount;
  }, [accounts.items, selectedAccount]);

  const lensItems = useMemo<LensItem<UserLens>[]>(
    () => [
      { key: 'all', label: '全部成员', count: summary.total },
      { key: 'admin', label: '管理员', count: summary.admin, dotClass: 'bg-accent' },
      { key: 'operator', label: '操作员', count: summary.operator, dotClass: 'bg-(--info)' },
      { key: 'viewer', label: '只读', count: summary.viewer, dotClass: 'bg-text-muted' },
      { key: 'invited', label: '待接受邀请', count: summary.invited, dotClass: 'bg-warning' },
    ],
    [summary],
  );

  const openMember = useCallback((row: Account, trigger?: HTMLElement | null) => {
    lastTriggerRef.current =
      trigger ?? (document.activeElement instanceof HTMLElement ? document.activeElement : null);
    setSelectedAccount(row);
    setDrawerOpen(true);
  }, []);

  const restoreFocus = useCallback(() => {
    if (lastTriggerRef.current?.isConnected) {
      lastTriggerRef.current.focus();
    }
  }, []);

  const clearFilters = useCallback(() => {
    setQuery('');
    urlPage.write(urlPage.cursor, urlPage.pageSize, { lens: null, q: null });
  }, [setQuery, urlPage]);

  const handleManualRefresh = useCallback(async () => {
    if (await accounts.refresh()) {
      toast({
        id: 'users-manual-refresh',
        type: 'success',
        title: '团队成员列表已刷新',
      });
    }
  }, [accounts, toast]);

  const handleSilentRefresh = useCallback(async () => {
    await accounts.refresh();
  }, [accounts]);

  const handleCreatedRefresh = useCallback(async () => {
    await accounts.refresh(true);
  }, [accounts]);

  const columns = useMemo<DataColumn<Account>[]>(
    () => [
      {
        key: 'username',
        label: '成员',
        render: (_, row) => (
          <div className="flex min-w-0 items-center gap-3">
            <Avatar name={row.username} size="sm" className="shrink-0" />
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="font-medium text-foreground wrap-anywhere">{row.username}</span>
                {row.id === session.user.id && (
                  <Badge size="sm" tone="info" outline>
                    当前账号
                  </Badge>
                )}
              </div>
              <p
                className="truncate text-(length:--text-xs) font-normal text-text-secondary"
                title={row.email || undefined}
              >
                {row.email || '未设置邮箱'}
              </p>
            </div>
          </div>
        ),
      },
      {
        key: 'role',
        label: '角色',
        width: 116,
        mobileRole: 'status',
        render: (_, row) => {
          const def = ROLE_DEFINITIONS[row.role];
          return (
            <Badge size="sm" tone={def.tone} outline={def.outline}>
              {def.label}
            </Badge>
          );
        },
      },
      {
        key: 'status',
        label: '状态',
        width: 224,
        mobileRole: 'wide',
        render: (_, row) =>
          row.status === 'invited' ? (
            <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
              <Badge size="sm" tone="warning" dot>
                待接受邀请
              </Badge>
              {row.expires_at && (
                <span className="text-(length:--text-xs) text-text-secondary tabular-nums">
                  有效期至 <LocalTimestamp value={row.expires_at} compact />
                </span>
              )}
            </div>
          ) : (
            <Badge size="sm" tone={row.status === 'active' ? 'success' : 'neutral'} dot>
              {row.status === 'active' ? '已启用' : '已停用'}
            </Badge>
          ),
      },
      {
        key: 'actions',
        label: '操作',
        sortable: false,
        numeric: true,
        width: 104,
        mobileRole: 'actions',
        render: (_, row) => (
          <Button
            type="button"
            size="sm"
            variant="secondary"
            aria-label={`管理 ${row.username}`}
            onClick={(event) => {
              event.stopPropagation();
              openMember(row, event.currentTarget);
            }}
          >
            管理
          </Button>
        ),
      },
    ],
    [openMember, session.user.id],
  );

  if (!isAdmin) {
    return (
      <>
        <section aria-label="权限提示" className="v-card">
          <EmptyStates
            variant="forbidden"
            title="需要管理员权限"
            description={`当前账号 ${session.user.username} 的角色为${ROLE_DEFINITIONS[session.user.role].label}，仅管理员可查看或管理团队成员。`}
          />
        </section>
        <RolePermissions isAdmin={false} currentRole={session.user.role} />
      </>
    );
  }

  return (
    <>
      <LensStrip
        items={lensItems}
        activeKey={lens}
        onChange={setLens}
        label="按角色与状态筛选成员"
        loaded={accounts.loaded}
      />

      <div className="flex min-w-0 flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div className="w-full min-w-0 sm:max-w-72 sm:flex-1">
          <SearchField
            hideLabel
            label="搜索团队成员"
            placeholder="搜索用户名或邮箱"
            value={query}
            onValueChange={setQuery}
          />
        </div>
        <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 sm:justify-end">
          <Button
            type="button"
            variant="secondary"
            loading={accounts.loading}
            disabled={accounts.loading}
            onClick={() => void handleManualRefresh()}
          >
            <RefreshCw size={16} strokeWidth={1.75} aria-hidden="true" />
            刷新列表
          </Button>
          <InviteUser session={session} onCreated={handleCreatedRefresh} />
        </div>
      </div>

      <section
        aria-label="团队成员列表"
        className="min-w-0 sm:rounded-(--radius-surface) sm:border-[1px] sm:border-border sm:bg-surface sm:p-5"
      >
        {accounts.loaded && isMultiPage && (
          <p className="mb-3 text-(length:--text-xs) text-text-secondary tabular-nums">
            {accounts.onFirstPage ? '正在浏览游标所在页' : `当前展示第 ${accounts.page} 页记录`}
            ，顶部计数与搜索筛选仅作用于当前页。
          </p>
        )}
        <DataTable
          loaded={accounts.loaded}
          rows={filteredAccounts}
          columns={columns}
          rowKey="id"
          caption="团队成员列表"
          loading={accounts.loading}
          error={accounts.error}
          onRetry={accounts.retry}
          onRowClick={(row) => openMember(row)}
          unknownMessage="团队成员列表尚未读取"
          emptyMessage={hasFilter ? '没有匹配的团队成员' : '暂无团队成员'}
          emptyState={{
            variant: hasFilter ? 'no-results' : 'empty',
            action: hasFilter ? (
              <Button type="button" variant="secondary" onClick={clearFilters}>
                <ListFilter size={16} strokeWidth={1.75} aria-hidden="true" />
                清除筛选
              </Button>
            ) : undefined,
          }}
        />
        {accounts.loaded && (accounts.items.length > 0 || accounts.hasPrevious) && (
          <div className="mt-4">
            <Pagination
              label="用户分页"
              page={accounts.page}
              onFirstPage={accounts.onFirstPage}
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
      </section>

      <RolePermissions
        isAdmin
        currentRole={session.user.role}
        summary={summary}
        countsLoaded={accounts.loaded && !isMultiPage}
      />

      <MemberDetailDrawer
        account={activeAccount}
        open={drawerOpen}
        session={session}
        isLastKnownAdmin={
          !isMultiPage &&
          activeAccount?.status === 'active' &&
          activeAccount.role === 'admin' &&
          summary.activeAdmins <= 1
        }
        onOpenChange={setDrawerOpen}
        onChanged={handleSilentRefresh}
        returnFocus={restoreFocus}
      />
    </>
  );
}
