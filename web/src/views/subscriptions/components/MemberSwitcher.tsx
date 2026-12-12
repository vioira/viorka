import { Check, ChevronDown, CornerDownLeft, Loader2 } from 'lucide-react';
import { type KeyboardEvent, useEffect, useId, useRef, useState } from 'react';
import { useLocation, useNavigate } from 'react-router';
import { getMember, listMembers, type MemberDetail, type MemberSummary } from '@/api/members';
import type { BadgeTone } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/arc/popover/popover';
import { SearchField } from '@/components/arc/search-field/search-field';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import EmptyStates from '@/components/empty-states';
import InitialSkeleton from '@/components/initial-skeleton';
import { focusSwitcher, useSwitcherList } from '@/hooks/use-switcher-list';
import { memberStatusBadge, memberTagPillClass } from './member-tag-meta';

interface CachedMemberSnapshot {
  items: MemberSummary[];
  hasMore: boolean;
  totalAll: number;
}

function CategoryDot({ category, disabled }: { category?: string; disabled?: boolean }) {
  const cls = disabled
    ? 'bg-danger'
    : category === 'healthy'
      ? 'bg-success'
      : category === 'attention'
        ? 'bg-warning'
        : category === 'quota'
          ? 'bg-danger'
          : 'bg-text-muted';
  return <span aria-hidden="true" className={`size-2 shrink-0 rounded-full ${cls}`} />;
}

function toneDotClass(tone: BadgeTone): string {
  if (tone === 'success') return 'bg-success';
  if (tone === 'warning') return 'bg-warning';
  if (tone === 'danger') return 'bg-danger';
  return 'bg-text-muted';
}

function toneTextClass(tone: BadgeTone): string {
  if (tone === 'success') return 'text-(--status-positive-text)';
  if (tone === 'warning') return 'text-(--status-warning-text)';
  if (tone === 'danger') return 'text-(--status-negative-text)';
  return 'text-text-muted';
}

export function nextActiveIndex(current: number, total: number, delta: 1 | -1): number {
  if (total <= 0) return -1;
  if (current < 0 || current >= total) return delta > 0 ? 0 : total - 1;
  return (current + delta + total) % total;
}

export function resolveInitialActiveIndex(
  items: MemberSummary[],
  currentMemberId?: string,
): number {
  if (items.length === 0) return -1;
  if (currentMemberId) {
    const idx = items.findIndex((item) => item.id === currentMemberId);
    if (idx >= 0) return idx;
  }
  return 0;
}

export interface MemberSwitcherListProps {
  listboxId: string;
  members: MemberSummary[] | null;
  currentMemberId?: string;
  query: string;
  debouncedQuery: string;
  loading: boolean;
  hasMore: boolean;
  totalAll: number | null;
  activeIndex: number;
  switchingId: string | null;
  onActiveIndexChange: (index: number) => void;
  onSelect: (item: MemberSummary) => void;
  onRetry: () => void;
  onClearSearch: () => void;
  onListKeyDown?: (event: KeyboardEvent<HTMLDivElement>) => void;
  registerOptionRef?: (id: string, node: HTMLButtonElement | null) => void;
}

export function MemberSwitcherList({
  listboxId,
  members,
  currentMemberId,
  query,
  debouncedQuery,
  loading,
  hasMore,
  totalAll,
  activeIndex,
  switchingId,
  onActiveIndexChange,
  onSelect,
  onRetry,
  onClearSearch,
  onListKeyDown,
  registerOptionRef,
}: MemberSwitcherListProps) {
  const list = useSwitcherList(
    resolveInitialActiveIndex(members ?? [], currentMemberId),
    activeIndex,
  );
  const hasKeyword = Boolean(query.trim());
  const hasDebouncedKeyword = Boolean(debouncedQuery);

  if (members === null && loading) {
    return (
      <div className="p-3">
        <InitialSkeleton label="正在读取订阅用户" lines={4} />
      </div>
    );
  }

  if (members === null) {
    return (
      <div className="p-3">
        <EmptyStates
          headingLevel={3}
          compact
          variant="unknown"
          title="用户列表尚未读取"
          action={
            <Button variant="secondary" size="sm" onClick={onRetry}>
              重新加载
            </Button>
          }
        />
      </div>
    );
  }

  if (members.length === 0) {
    return (
      <div className="p-3">
        <EmptyStates
          headingLevel={3}
          compact
          variant={hasKeyword ? 'no-results' : 'empty'}
          title={hasKeyword ? '没有匹配的用户' : '暂无可切换的订阅用户'}
          action={
            hasKeyword ? (
              <Button variant="secondary" size="sm" onClick={onClearSearch}>
                清除筛选
              </Button>
            ) : undefined
          }
        />
      </div>
    );
  }

  const summaryText = loading
    ? hasKeyword
      ? '正在筛选…'
      : '正在同步列表…'
    : hasDebouncedKeyword
      ? `匹配 ${members.length} 位用户`
      : hasMore
        ? `显示前 ${members.length} 位${totalAll ? ` / 共 ${totalAll} 位` : ''}`
        : `共 ${members.length} 位订阅用户`;

  return (
    <div className="flex min-h-0 min-w-0 flex-col">
      <div className="flex shrink-0 items-center justify-between gap-2 px-3.5 pt-2 pb-1 text-(length:--text-xs) text-text-muted">
        <span className="inline-flex min-w-0 items-center gap-1.5 truncate tabular-nums">
          {loading && (
            <Loader2
              size={12}
              strokeWidth={1.75}
              className="shrink-0 animate-spin motion-reduce:animate-none"
              aria-hidden="true"
            />
          )}
          <span className="truncate">{summaryText}</span>
        </span>
        {members.length > 1 && (
          <span className="hidden shrink-0 text-text-muted sm:inline" aria-hidden="true">
            ↑↓ 选择 Enter 切换
          </span>
        )}
      </div>

      <div
        className="max-h-72 overflow-y-auto overscroll-contain px-2.5 pt-1 pb-2.5"
        aria-busy={loading}
      >
        <div
          ref={list}
          id={listboxId}
          role="listbox"
          aria-label="订阅用户列表"
          className="space-y-1"
          onKeyDown={onListKeyDown}
        >
          {members.map((item, index) => {
            const current = item.id === currentMemberId;
            const active = index === activeIndex;
            const isSwitching = switchingId === item.id;
            const dimmed = switchingId !== null && !isSwitching;
            const badge = memberStatusBadge(item);
            const tags = item.tags ?? [];
            const hasEmail = Boolean(item.email);
            const hasTags = tags.length > 0;
            const visibleTags = tags.slice(0, hasEmail ? 1 : 2);
            const extraTagCount = tags.length - visibleTags.length;

            const rowToneClass = active
              ? 'border-(--table-row-selected-border) bg-(--table-row-selected)'
              : 'border-transparent bg-transparent hover:bg-(--navigation-hover)';

            return (
              <button
                key={item.id}
                ref={(node) => registerOptionRef?.(item.id, node)}
                id={`${listboxId}-option-${item.id}`}
                type="button"
                role="option"
                data-active={active ? 'true' : undefined}
                aria-selected={current}
                aria-current={current ? 'page' : undefined}
                disabled={switchingId !== null}
                onMouseEnter={() => onActiveIndexChange(index)}
                onFocus={() => onActiveIndexChange(index)}
                onClick={() => onSelect(item)}
                className={`flex min-h-13 w-full cursor-pointer items-center justify-between gap-3 rounded-(--radius-control) border px-2.5 py-2 text-left transition-colors duration-(--duration-instant) disabled:cursor-wait ${rowToneClass} ${dimmed ? 'opacity-55' : ''}`}
              >
                <span className="flex min-w-0 flex-1 items-center gap-2.5">
                  <span
                    aria-hidden="true"
                    className={`size-2 shrink-0 rounded-full ${toneDotClass(badge.tone)}`}
                  />
                  <span className="min-w-0 flex-1 space-y-0.5">
                    <span
                      className="block wrap-anywhere text-(length:--text-sm) font-medium text-foreground sm:truncate"
                      title={item.username}
                    >
                      {item.username}
                    </span>
                    <span className="flex min-w-0 items-center gap-1.5 text-(length:--text-xs)">
                      {hasEmail ? (
                        <span className="min-w-0 truncate text-text-secondary" title={item.email}>
                          {item.email}
                        </span>
                      ) : !hasTags ? (
                        <span className="truncate text-text-muted">未填写邮箱</span>
                      ) : null}
                      {hasTags && (
                        <span className="flex min-w-0 shrink-0 items-center gap-1">
                          {visibleTags.map((tag) => (
                            <span
                              key={tag.id}
                              className={`inline-flex max-w-20 truncate rounded-full border px-1.5 text-(length:--text-xs) leading-[1.35] ${memberTagPillClass(tag.tone)}`}
                              title={tag.name}
                            >
                              {tag.name}
                            </span>
                          ))}
                          {extraTagCount > 0 && (
                            <span className="text-(length:--text-xs) tabular-nums text-text-muted">
                              +{extraTagCount}
                            </span>
                          )}
                        </span>
                      )}
                    </span>
                  </span>
                </span>

                <span className="flex shrink-0 items-center gap-2">
                  <span
                    className={`text-(length:--text-xs) font-medium ${toneTextClass(badge.tone)}`}
                  >
                    {badge.label}
                  </span>
                  <span className="flex size-4 shrink-0 items-center justify-center text-accent">
                    {isSwitching ? (
                      <Loader2
                        size={14}
                        strokeWidth={1.75}
                        className="animate-spin motion-reduce:animate-none"
                        aria-hidden="true"
                      />
                    ) : current ? (
                      <Check size={15} strokeWidth={2} aria-hidden="true" />
                    ) : active ? (
                      <CornerDownLeft size={14} strokeWidth={1.75} aria-hidden="true" />
                    ) : null}
                  </span>
                </span>
              </button>
            );
          })}
        </div>
      </div>
    </div>
  );
}

export default function MemberSwitcher({
  member,
  missing,
}: {
  member: MemberDetail | null;
  missing: boolean;
}) {
  const listboxId = useId();
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const [debounced, setDebounced] = useState('');
  const [revision, setRevision] = useState(0);
  const [members, setMembers] = useState<MemberSummary[] | null>(null);
  const [hasMore, setHasMore] = useState(false);
  const [totalAll, setTotalAll] = useState<number | null>(null);
  const [loading, setLoading] = useState(false);
  const [switchingId, setSwitchingId] = useState<string | null>(null);
  const [activeIndex, setActiveIndex] = useState(-1);

  const switchingRef = useRef<AbortController | null>(null);
  const searchInputRef = useRef<HTMLInputElement | null>(null);
  const optionRefs = useRef(new Map<string, HTMLButtonElement>());
  const cachedUnfilteredRef = useRef<CachedMemberSnapshot | null>(null);
  const userNavigatedRef = useRef(false);

  const { toast } = useToastStack();
  const navigate = useNavigate();
  const { search, state } = useLocation();

  useEffect(() => () => switchingRef.current?.abort(), []);

  useEffect(() => {
    const trimmed = query.trim();
    if (trimmed === debounced) return;
    if (trimmed === '') {
      setDebounced('');
      const cached = cachedUnfilteredRef.current;
      if (cached) {
        setMembers(cached.items);
        setHasMore(cached.hasMore);
        setTotalAll(cached.totalAll);
        userNavigatedRef.current = false;
        setActiveIndex(resolveInitialActiveIndex(cached.items, member?.id));
      }
      return;
    }
    const timer = window.setTimeout(() => setDebounced(trimmed), 180);
    return () => window.clearTimeout(timer);
  }, [debounced, member?.id, query]);

  useEffect(() => {
    if (!open) return;
    void revision;
    const controller = new AbortController();
    setLoading(true);
    listMembers(debounced, 'all', 1, 50, controller.signal)
      .then((res) => {
        if (controller.signal.aborted) return;
        const nextHasMore = res.total > res.items.length;
        const nextTotalAll = res.total;
        setMembers(res.items);
        setHasMore(nextHasMore);
        setTotalAll(nextTotalAll);
        if (debounced === '') {
          cachedUnfilteredRef.current = {
            items: res.items,
            hasMore: nextHasMore,
            totalAll: nextTotalAll,
          };
        }
        setActiveIndex((previous) => {
          if (!userNavigatedRef.current) {
            return resolveInitialActiveIndex(res.items, member?.id);
          }
          if (res.items.length === 0) return -1;
          return Math.min(Math.max(previous, 0), res.items.length - 1);
        });
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted) return;
        toast({
          id: 'member-switcher-list',
          type: 'error',
          title: '未能读取订阅用户列表',
          description: error instanceof Error ? error.message : '请重新读取列表。',
          action: {
            label: '重试',
            onClick: () => setRevision((v) => v + 1),
          },
        });
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [debounced, member?.id, open, revision, toast]);

  function handleOpenChange(next: boolean) {
    setOpen(next);
    if (next) {
      userNavigatedRef.current = false;
      const cached = cachedUnfilteredRef.current;
      if (cached) {
        setMembers(cached.items);
        setHasMore(cached.hasMore);
        setTotalAll(cached.totalAll);
        setActiveIndex(resolveInitialActiveIndex(cached.items, member?.id));
      }
      return;
    }
    switchingRef.current?.abort();
    setQuery('');
    setDebounced('');
    setActiveIndex(-1);
    userNavigatedRef.current = false;
  }

  function registerOptionRef(id: string, node: HTMLButtonElement | null) {
    if (node) optionRefs.current.set(id, node);
    else optionRefs.current.delete(id);
  }

  function moveActive(delta: 1 | -1, focusButton: boolean) {
    if (!members || members.length === 0) return;
    userNavigatedRef.current = true;
    const next = nextActiveIndex(activeIndex, members.length, delta);
    setActiveIndex(next);
    const target = members[next];
    if (!target) return;
    const node = optionRefs.current.get(target.id);
    node?.scrollIntoView?.({ block: 'nearest' });
    if (focusButton) node?.focus();
  }

  async function switchToMember(id: string) {
    switchingRef.current?.abort();
    const controller = new AbortController();
    switchingRef.current = controller;
    setSwitchingId(id);
    try {
      const nextMember = await getMember(id, controller.signal);
      if (controller.signal.aborted) return;
      await navigate(`/subscriptions/members/${encodeURIComponent(id)}${search}`, {
        state: { initialMember: nextMember, listReturn: state?.listReturn },
        preventScrollReset: true,
      });
      setOpen(false);
    } catch (error) {
      if (!controller.signal.aborted) {
        toast({
          id: 'member-switcher-select',
          type: 'error',
          title: '未能切换订阅用户',
          description: error instanceof Error ? error.message : '请重试。',
        });
      }
    } finally {
      if (switchingRef.current === controller) {
        switchingRef.current = null;
        setSwitchingId(null);
      }
    }
  }

  function selectMember(item: MemberSummary) {
    if (switchingId !== null) return;
    if (item.id === member?.id) {
      setOpen(false);
      return;
    }
    void switchToMember(item.id);
  }

  function handleSearchKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.nativeEvent.isComposing || event.keyCode === 229) return;
    if (event.key === 'ArrowDown') {
      event.preventDefault();
      moveActive(1, false);
    } else if (event.key === 'ArrowUp') {
      event.preventDefault();
      moveActive(-1, false);
    } else if (event.key === 'Enter' && members && members.length > 0) {
      const target = members[activeIndex] ?? members[0];
      if (!target) return;
      event.preventDefault();
      selectMember(target);
    }
  }

  function handleListKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (event.key === 'ArrowDown') {
      event.preventDefault();
      moveActive(1, true);
    } else if (event.key === 'ArrowUp') {
      event.preventDefault();
      moveActive(-1, true);
    } else if (event.key === 'Home' && members && members.length > 0) {
      event.preventDefault();
      userNavigatedRef.current = true;
      setActiveIndex(0);
      const node = optionRefs.current.get(members[0].id);
      node?.scrollIntoView?.({ block: 'nearest' });
      node?.focus();
    } else if (event.key === 'End' && members && members.length > 0) {
      event.preventDefault();
      const last = members.length - 1;
      userNavigatedRef.current = true;
      setActiveIndex(last);
      const node = optionRefs.current.get(members[last].id);
      node?.scrollIntoView?.({ block: 'nearest' });
      node?.focus();
    }
  }

  const label = member?.username || (missing ? '用户不可用' : '正在读取用户');
  const activeItem = members && activeIndex >= 0 ? members[activeIndex] : undefined;
  const activeOptionId = activeItem ? `${listboxId}-option-${activeItem.id}` : undefined;

  return (
    <div className="min-w-0 max-w-full sm:max-w-88">
      <Popover open={open} onOpenChange={handleOpenChange}>
        <PopoverTrigger asChild>
          <button
            type="button"
            className="group flex max-sm:gap-1 max-sm:px-2 max-[22.5rem]:px-1 min-h-(--control-height-md) w-full max-w-full cursor-pointer items-center gap-2 rounded-(--radius-control) border border-border bg-(--button-secondary-background) px-3 text-left text-(length:--text-sm) text-foreground transition-colors duration-(--duration-fast) hover:border-border-strong hover:bg-(--button-secondary-hover) active:bg-surface-muted data-[state=open]:border-border-strong data-[state=open]:bg-surface-muted lg:w-72"
            aria-label={`切换订阅用户，当前 ${label}`}
          >
            <CategoryDot category={member?.category} disabled={member?.disabled} />
            <span className="flex min-w-0 flex-1 items-baseline gap-2">
              <span
                className="min-w-0 font-medium max-sm:line-clamp-2 max-sm:wrap-anywhere max-sm:leading-tight sm:truncate"
                title={label}
              >
                {label}
              </span>
              {member?.email && (
                <span
                  className="hidden min-w-0 shrink truncate text-(length:--text-xs) text-text-muted sm:inline"
                  title={member.email}
                >
                  {member.email}
                </span>
              )}
            </span>
            <ChevronDown
              size={16}
              strokeWidth={1.75}
              className="shrink-0 text-text-muted max-[22.5rem]:hidden transition-transform duration-(--duration-fast) ease-(--ease-standard) group-data-[state=open]:rotate-180 motion-reduce:transition-none"
              aria-hidden="true"
            />
          </button>
        </PopoverTrigger>
        <PopoverContent
          align="start"
          sideOffset={6}
          aria-label="切换订阅用户"
          className="flex w-[min(22rem,calc(100vw-2rem))] flex-col scroll-pt-16 p-0!"
          onOpenAutoFocus={(event) => focusSwitcher(event, searchInputRef.current)}
        >
          <div className="sticky top-0 z-1 shrink-0 border-b border-border-subtle bg-surface-raised p-2.5">
            <SearchField
              ref={searchInputRef}
              label="快速筛选用户"
              hideLabel
              placeholder="搜索用户、邮箱或标签"
              role="combobox"
              aria-expanded={open}
              aria-controls={listboxId}
              aria-activedescendant={activeOptionId}
              aria-autocomplete="list"
              value={query}
              onValueChange={(value) => {
                userNavigatedRef.current = false;
                setQuery(value);
              }}
              onKeyDown={handleSearchKeyDown}
            />
          </div>
          <MemberSwitcherList
            listboxId={listboxId}
            members={members}
            currentMemberId={member?.id}
            query={query}
            debouncedQuery={debounced}
            loading={loading}
            hasMore={hasMore}
            totalAll={totalAll}
            activeIndex={activeIndex}
            switchingId={switchingId}
            onActiveIndexChange={(index) => {
              userNavigatedRef.current = true;
              setActiveIndex(index);
            }}
            onSelect={selectMember}
            onRetry={() => setRevision((v) => v + 1)}
            onClearSearch={() => {
              userNavigatedRef.current = false;
              setQuery('');
              searchInputRef.current?.focus();
            }}
            onListKeyDown={handleListKeyDown}
            registerOptionRef={registerOptionRef}
          />
        </PopoverContent>
      </Popover>
    </div>
  );
}
