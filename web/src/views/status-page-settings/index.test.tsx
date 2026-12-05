import { renderToStaticMarkup } from 'react-dom/server';
import { createMemoryRouter, Outlet, RouterProvider } from 'react-router';
import { describe, expect, it, vi } from 'vitest';
import type { Session } from '@/api/auth';
import type { NodeRecord } from '@/api/nodes';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import StatusNodePool from './components/StatusNodePool';
import StatusPublishedEditor from './components/StatusPublishedEditor';
import StatusPageSettings from './index';

function renderWithSession(role: Session['user']['role']) {
  const session: Session = {
    csrf_token: 'csrf',
    expires_at: '2026-12-01T00:00:00Z',
    user: { id: 'u1', username: 'alice', role },
  };
  const router = createMemoryRouter(
    [
      {
        element: <Outlet context={session} />,
        children: [{ path: '/nodes/public-status', element: <StatusPageSettings /> }],
      },
    ],
    { initialEntries: ['/nodes/public-status'] },
  );
  return renderToStaticMarkup(
    <ToastStackProvider>
      <RouterProvider router={router} />
    </ToastStackProvider>,
  );
}

const sampleNodes: NodeRecord[] = [
  {
    id: 'n1',
    name: '东京-01',
    kind: 'vps',
    state: 'online',
    last_seen_at: '2026-11-25T00:00:00Z',
    os: 'debian',
    arch: 'amd64',
    agent_version: '0.4.2',
    location: { country_code: 'JP', subdivision: '', city: 'Tokyo' },
    categories: [
      { id: 'g1', kind: 'group', name: '亚太节点', shared: true },
      { id: 't1', kind: 'tag', name: 'CN2', shared: true },
    ],
  },
  {
    id: 'n2',
    name: '香港-NAT',
    kind: 'nat',
    state: 'offline',
    last_seen_at: '2026-11-25T00:00:00Z',
    os: 'ubuntu',
    arch: 'amd64',
    agent_version: '0.4.2',
    categories: [{ id: 'g2', kind: 'group', name: '内部分组', shared: false }],
  },
];

describe('StatusPageSettings views', () => {
  it('blocks non-admin accounts with forbidden empty state', () => {
    const html = renderWithSession('viewer');
    expect(html).toContain('需要管理员权限');
    expect(html).toContain('alice');
    expect(html).not.toContain('发布状态页');
  });

  it('renders loading skeleton on initial admin mount', () => {
    const html = renderWithSession('admin');
    expect(html).toContain('aria-busy="true"');
    expect(html).toContain('正在读取公开状态页配置');
  });

  it('renders StatusNodePool with search, group selector, batch add, and visibility labels', () => {
    const html = renderToStaticMarkup(
      <StatusNodePool
        nodes={sampleNodes}
        selectedIds={new Set(['n1'])}
        disabled={false}
        onToggleNode={vi.fn()}
        onAddNodes={vi.fn()}
        onRemoveNodes={vi.fn()}
      />,
    );
    expect(html).toContain('共 2 台节点');
    expect(html).toContain('加入全部 (1)');
    expect(html).toContain('全部分组 (2)');
    expect(html).toContain('亚太节点');
    expect(html).toContain('内部分组（未公开）');
  });

  it('renders StatusPublishedEditor empty state with quick add online action', () => {
    const html = renderToStaticMarkup(
      <StatusPublishedEditor
        entries={[]}
        nodeMap={new Map(sampleNodes.map((n) => [n.id, n]))}
        savedAliasMap={new Map()}
        onlineCount={1}
        disabled={false}
        aliasInputRefs={{ current: new Map() }}
        onOpenMobilePicker={vi.fn()}
        onFocusFirstInvalid={vi.fn()}
        onUpdateNode={vi.fn()}
        onReorderNodes={vi.fn()}
        onRemoveNode={vi.fn()}
        onAddAllOnline={vi.fn()}
        onSortByAlias={vi.fn()}
        onSortOnlineFirst={vi.fn()}
        onSortByGroup={vi.fn()}
        onResetAliases={vi.fn()}
        onClearAll={vi.fn()}
      />,
    );
    expect(html).toContain('尚未选择公开节点');
    expect(html).toContain('添加全部在线节点 (1)');
    expect(html).toContain('选择节点');
  });

  it('renders StatusPublishedEditor compact rows, diff badges, and inline alias errors', () => {
    const html = renderToStaticMarkup(
      <StatusPublishedEditor
        entries={[
          { id: 'n1', alias: 'Tokyo Edge' },
          { id: 'n2', alias: '   ' },
        ]}
        nodeMap={new Map(sampleNodes.map((n) => [n.id, n]))}
        savedAliasMap={new Map([['n1', '东京-01']])}
        onlineCount={1}
        disabled={false}
        aliasInputRefs={{ current: new Map() }}
        onOpenMobilePicker={vi.fn()}
        onFocusFirstInvalid={vi.fn()}
        onUpdateNode={vi.fn()}
        onReorderNodes={vi.fn()}
        onRemoveNode={vi.fn()}
        onAddAllOnline={vi.fn()}
        onSortByAlias={vi.fn()}
        onSortOnlineFirst={vi.fn()}
        onSortByGroup={vi.fn()}
        onResetAliases={vi.fn()}
        onClearAll={vi.fn()}
      />,
    );
    expect(html).toContain('2 / 128');
    expect(html).toContain('1 项待修正');
    expect(html).toContain('当前位置 1');
    expect(html).toContain('当前位置 2');
    expect(html).toContain('已改名');
    expect(html).toContain('新增');
    expect(html).toContain('亚太节点');
    expect(html).toContain('CN2');
    expect(html).toContain('分组「内部分组」未公开');
    expect(html).toContain('请输入公开别名');
    expect(html).toContain('将 Tokyo Edge 的别名恢复为原名');
    expect(html).toContain('sm:hidden!');
    expect(html).toContain('max-sm:hidden!');
  });

  it('vertically centers uncategorized node rows within control height while keeping items-start for errors and categorized rows', () => {
    const plainNode: NodeRecord = {
      id: 'n3',
      name: '华为云SG',
      kind: 'vps',
      state: 'online',
      last_seen_at: '2026-11-25T00:00:00Z',
      os: 'debian',
      arch: 'amd64',
      agent_version: '0.4.2',
      location: { country_code: 'SG', subdivision: '', city: 'Singapore' },
    };
    const html = renderToStaticMarkup(
      <StatusPublishedEditor
        entries={[
          { id: 'n3', alias: '' },
          { id: 'n1', alias: '东京-01' },
        ]}
        nodeMap={new Map([...sampleNodes, plainNode].map((n) => [n.id, n]))}
        savedAliasMap={new Map([['n1', '东京-01']])}
        onlineCount={2}
        disabled={false}
        aliasInputRefs={{ current: new Map() }}
        onOpenMobilePicker={vi.fn()}
        onFocusFirstInvalid={vi.fn()}
        onUpdateNode={vi.fn()}
        onReorderNodes={vi.fn()}
        onRemoveNode={vi.fn()}
        onAddAllOnline={vi.fn()}
        onSortByAlias={vi.fn()}
        onSortOnlineFirst={vi.fn()}
        onSortByGroup={vi.fn()}
        onResetAliases={vi.fn()}
        onClearAll={vi.fn()}
      />,
    );
    expect(html).toContain('items-start');
    expect(html).toContain('sm:flex sm:min-h-(--control-height-md) sm:items-center');
    expect(html).toContain('sm:block sm:pt-1');
    expect(html).toContain('min-h-9 items-center');
  });
});
