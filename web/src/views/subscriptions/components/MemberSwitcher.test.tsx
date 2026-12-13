import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router';
import { describe, expect, it } from 'vitest';
import { BrowserSocket } from '@/api/browser-socket';
import type { MemberSummary } from '@/api/members';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import { SocketContext } from '@/hooks/realtime-context';
import { SessionSnapshotsProvider } from '@/hooks/session-snapshots-context';
import MemberSwitcher, {
  MemberSwitcherList,
  nextActiveIndex,
  resolveInitialActiveIndex,
} from './MemberSwitcher';

function makeMember(overrides: Partial<MemberSummary> = {}): MemberSummary {
  return {
    id: 'm-1',
    username: 'confirm-timing-1204',
    email: '',
    disabled: false,
    created_at: '2026-12-01T00:00:00Z',
    version: 1,
    category: 'healthy',
    relay_quota: {
      limit_bytes: 0,
      used_bytes: 0,
      reset_day: 0,
      expires_at: '',
      status: 'active',
    },
    subscription_quota: {
      limit_bytes: 0,
      used_bytes: 0,
      reset_day: 0,
      expires_at: '',
      status: 'active',
    },
    relay_count: 0,
    has_subscription: true,
    service_total: 1,
    service_available: 1,
    service_pending: 0,
    service_attention: 0,
    tags: [],
    ...overrides,
  };
}

describe('MemberSwitcher navigation helpers', () => {
  it('wraps keyboard navigation cleanly in both directions', () => {
    expect(nextActiveIndex(-1, 0, 1)).toBe(-1);
    expect(nextActiveIndex(-1, 3, 1)).toBe(0);
    expect(nextActiveIndex(-1, 3, -1)).toBe(2);
    expect(nextActiveIndex(0, 3, 1)).toBe(1);
    expect(nextActiveIndex(2, 3, 1)).toBe(0);
    expect(nextActiveIndex(0, 3, -1)).toBe(2);
  });

  it('resolves initial active index to current member when present', () => {
    const items = [makeMember({ id: 'm-1' }), makeMember({ id: 'm-2', username: 'test' })];
    expect(resolveInitialActiveIndex(items, 'm-2')).toBe(1);
    expect(resolveInitialActiveIndex(items, 'missing')).toBe(0);
    expect(resolveInitialActiveIndex([], 'm-1')).toBe(-1);
  });
});

describe('MemberSwitcher rendering', () => {
  it('renders left-aligned full-width listbox options with status, tags, and current indicator', () => {
    const items = [
      makeMember({
        id: 'm-1',
        username: 'confirm-timing-1204',
        email: '',
        tags: [
          { id: 't-1', name: '生产', tone: 'info' },
          { id: 't-2', name: 'VIP', tone: 'success' },
          { id: 't-3', name: '备用', tone: 'neutral' },
        ],
      }),
      makeMember({
        id: 'm-2',
        username: 'test',
        email: 'test@example.com',
        tags: [],
      }),
    ];

    const html = renderToStaticMarkup(
      <MemberSwitcherList
        listboxId="members-listbox"
        members={items}
        currentMemberId="m-2"
        query=""
        debouncedQuery=""
        loading={false}
        hasMore={false}
        totalAll={2}
        activeIndex={1}
        switchingId={null}
        onActiveIndexChange={() => {}}
        onSelect={() => {}}
        onRetry={() => {}}
        onClearSearch={() => {}}
      />,
    );

    expect(html).toContain('role="listbox"');
    expect(html).toContain('role="option"');
    expect(html).toContain('justify-between');
    expect(html).toContain('text-left');
    expect(html).toContain('confirm-timing-1204');
    expect(html).toContain('生产');
    expect(html).toContain('VIP');
    expect(html).toContain('+1');
    expect(html).toContain('test@example.com');
    expect(html).toContain('aria-current="page"');
    expect(html).toContain('data-active="true"');
    expect(html).toContain('共 2 位订阅用户');
  });

  it('highlights the pending keyboard target distinctly from the current member', () => {
    const items = [
      makeMember({ id: 'm-1', username: 'confirm-timing-1204' }),
      makeMember({ id: 'm-2', username: 'test' }),
    ];

    const html = renderToStaticMarkup(
      <MemberSwitcherList
        listboxId="members-listbox"
        members={items}
        currentMemberId="m-1"
        query=""
        debouncedQuery=""
        loading={false}
        hasMore={false}
        totalAll={2}
        activeIndex={1}
        switchingId={null}
        onActiveIndexChange={() => {}}
        onSelect={() => {}}
        onRetry={() => {}}
        onClearSearch={() => {}}
      />,
    );

    const buttons = html.match(/<button[\s\S]*?<\/button>/g) ?? [];
    expect(buttons).toHaveLength(2);
    expect(buttons[0]).toContain('aria-current="page"');
    expect(buttons[0]).not.toContain('data-active="true"');
    expect(buttons[0]).not.toContain('bg-(--table-row-selected)');
    expect(buttons[1]).toContain('data-active="true"');
    expect(buttons[1]).toContain('border-(--table-row-selected-border)');
    expect(buttons[1]).toContain('bg-(--table-row-selected)');
    expect(buttons[1]).toContain('lucide-corner-down-left');
  });

  it('shows clear-filter action for empty search results and reload action for unknown state', () => {
    const noResultsHtml = renderToStaticMarkup(
      <MemberSwitcherList
        listboxId="members-listbox"
        members={[]}
        query="nope"
        debouncedQuery="nope"
        loading={false}
        hasMore={false}
        totalAll={10}
        activeIndex={-1}
        switchingId={null}
        onActiveIndexChange={() => {}}
        onSelect={() => {}}
        onRetry={() => {}}
        onClearSearch={() => {}}
      />,
    );
    expect(noResultsHtml).toContain('没有匹配的用户');
    expect(noResultsHtml).toContain('清除筛选');

    const unknownHtml = renderToStaticMarkup(
      <MemberSwitcherList
        listboxId="members-listbox"
        members={null}
        query=""
        debouncedQuery=""
        loading={false}
        hasMore={false}
        totalAll={null}
        activeIndex={-1}
        switchingId={null}
        onActiveIndexChange={() => {}}
        onSelect={() => {}}
        onRetry={() => {}}
        onClearSearch={() => {}}
      />,
    );
    expect(unknownHtml).toContain('用户列表尚未读取');
    expect(unknownHtml).toContain('重新加载');
  });

  it('renders trigger safely on initial SSR render', () => {
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <ToastStackProvider>
          <SocketContext.Provider value={new BrowserSocket('test')}>
            <SessionSnapshotsProvider>
              <MemberSwitcher member={null} missing={false} />
            </SessionSnapshotsProvider>
          </SocketContext.Provider>
        </ToastStackProvider>
      </MemoryRouter>,
    );
    expect(html).toContain('正在读取用户');
    expect(html).toContain('切换订阅用户');
  });
});
