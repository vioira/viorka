import {
  Check,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  CornerDownLeft,
  Loader2,
} from 'lucide-react';
import { type KeyboardEvent, useEffect, useId, useMemo, useRef, useState } from 'react';
import { useLocation, useNavigate } from 'react-router';
import {
  readStatusDirectory,
  type StatusDirectoryNode,
  type StatusNode,
  statusAccessLost,
} from '@/api/public-status';
import { Button } from '@/components/arc/button/button';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/arc/popover/popover';
import { SearchField } from '@/components/arc/search-field/search-field';
import { CountryFlag } from '@/components/country-flag';
import EmptyStates from '@/components/empty-states';
import InitialSkeleton from '@/components/initial-skeleton';
import { focusSwitcher, useSwitcherList } from '@/hooks/use-switcher-list';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import { formatRegionCode } from '@/utils/ip-region';
import { statusNodeKind, statusRegion } from '../format';
import { useOverviewCache } from '../overview-cache';

function onlineDotClass(online: boolean): string {
  return online ? 'bg-success' : 'bg-danger';
}

function onlineTextClass(online: boolean): string {
  return online ? 'text-(--status-positive-text)' : 'text-(--status-negative-text)';
}

export function filterPublicNodes(
  nodes: StatusDirectoryNode[],
  query: string,
  onlineOnly: boolean,
): StatusDirectoryNode[] {
  const keyword = query.trim().toLowerCase();
  return nodes.filter((item) => {
    if (onlineOnly && !item.online) return false;
    if (!keyword) return true;
    return (
      item.alias.toLowerCase().includes(keyword) ||
      item.group.toLowerCase().includes(keyword) ||
      statusRegion(item).toLowerCase().includes(keyword) ||
      formatRegionCode(item.country).toLowerCase().includes(keyword)
    );
  });
}

export function nextPublicNodeActiveIndex(current: number, total: number, delta: 1 | -1): number {
  if (total <= 0) return -1;
  if (current < 0 || current >= total) return delta > 0 ? 0 : total - 1;
  return (current + delta + total) % total;
}

export function resolveInitialPublicNodeIndex(
  items: StatusDirectoryNode[],
  currentNodeId: string,
): number {
  if (items.length === 0) return -1;
  const idx = items.findIndex((item) => item.id === currentNodeId);
  return Math.max(idx, 0);
}

export interface PublicNodeSwitcherListProps {
  listboxId: string;
  directory: StatusDirectoryNode[] | null;
  nodes: StatusDirectoryNode[];
  filtered: StatusDirectoryNode[];
  currentId: string;
  query: string;
  onlineOnly: boolean;
  loading: boolean;
  activeIndex: number;
  onActiveIndexChange: (index: number) => void;
  onSelect: (id: string) => void;
  onRetry: () => void;
  onClearFilter: () => void;
  onListKeyDown?: (event: KeyboardEvent<HTMLDivElement>) => void;
  registerOptionRef?: (id: string, element: HTMLButtonElement | null) => void;
}

export function PublicNodeSwitcherList({
  listboxId,
  directory,
  nodes,
  filtered,
  currentId,
  query,
  onlineOnly,
  loading,
  activeIndex,
  onActiveIndexChange,
  onSelect,
  onRetry,
  onClearFilter,
  onListKeyDown,
  registerOptionRef,
}: PublicNodeSwitcherListProps) {
  const hasFilter = Boolean(query.trim()) || onlineOnly;
  const list = useSwitcherList(resolveInitialPublicNodeIndex(filtered, currentId), activeIndex);

  if (directory === null && loading) {
    return (
      <div className="p-3">
        <InitialSkeleton label="正在读取公开节点" lines={4} />
      </div>
    );
  }

  if (directory === null) {
    return (
      <div className="p-3">
        <EmptyStates
          headingLevel={3}
          compact
          variant="unknown"
          title="公开节点列表尚未读取"
          action={
            <Button variant="secondary" size="sm" onClick={onRetry}>
              重新加载
            </Button>
          }
        />
      </div>
    );
  }

  if (filtered.length === 0) {
    return (
      <div className="p-3">
        <EmptyStates
          headingLevel={3}
          compact
          variant={hasFilter ? 'no-results' : 'empty'}
          title={hasFilter ? '没有匹配的公开节点' : '暂无可切换的公开节点'}
          action={
            hasFilter ? (
              <Button variant="secondary" size="sm" onClick={onClearFilter}>
                清除筛选
              </Button>
            ) : undefined
          }
        />
      </div>
    );
  }

  const summaryText = loading
    ? '正在同步列表…'
    : hasFilter
      ? `匹配 ${filtered.length} 个节点`
      : `共 ${nodes.length} 个节点`;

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
        {filtered.length > 1 && (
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
          id={listboxId}
          ref={list}
          role="listbox"
          aria-label="公开节点列表"
          className="space-y-1"
          onKeyDown={onListKeyDown}
        >
          {filtered.map((item, index) => {
            const selected = item.id === currentId;
            const active = index === activeIndex;
            const itemRegion = statusRegion(item);
            const subtitle = `${item.group ? `${item.group} ` : ''}${itemRegion}`;

            const rowToneClass = active
              ? 'border-(--table-row-selected-border) bg-(--table-row-selected)'
              : 'border-transparent bg-transparent hover:bg-(--navigation-hover)';

            return (
              <button
                key={item.id}
                ref={(element) => registerOptionRef?.(item.id, element)}
                id={`${listboxId}-option-${item.id}`}
                type="button"
                role="option"
                data-active={active ? 'true' : undefined}
                aria-selected={selected}
                aria-current={selected ? 'page' : undefined}
                aria-label={`${item.alias}，${item.online ? '在线' : '离线'}，${statusNodeKind(item.kind)}，${itemRegion}${selected ? '，当前节点' : ''}`}
                onMouseEnter={() => onActiveIndexChange(index)}
                onFocus={() => onActiveIndexChange(index)}
                onClick={() => onSelect(item.id)}
                className={`flex min-h-13 w-full cursor-pointer items-center justify-between gap-3 rounded-(--radius-control) border px-2.5 py-2 text-left transition-colors duration-(--duration-instant) ${rowToneClass}`}
              >
                <span className="flex min-w-0 flex-1 items-center gap-2.5">
                  <span
                    aria-hidden="true"
                    className={`size-2 shrink-0 rounded-full ${onlineDotClass(item.online)}`}
                  />
                  <span className="min-w-0 flex-1 space-y-0.5">
                    <span
                      className="block wrap-anywhere text-(length:--text-sm) font-medium text-foreground sm:truncate"
                      title={item.alias}
                    >
                      {item.alias}
                    </span>
                    <span
                      className="flex min-w-0 items-center gap-2 text-(length:--text-xs) text-text-secondary"
                      title={subtitle}
                    >
                      {item.group && <span className="max-w-1/2 truncate">{item.group}</span>}
                      <span className="inline-flex min-w-0 items-center">
                        <CountryFlag code={item.country} className="mr-1 shrink-0" />
                        <span className="truncate">{itemRegion}</span>
                      </span>
                    </span>
                  </span>
                </span>

                <span className="flex shrink-0 items-center gap-2">
                  <span
                    className={`text-(length:--text-xs) font-medium ${onlineTextClass(item.online)}`}
                  >
                    {item.online ? '在线' : '离线'}
                  </span>
                  <span className="flex size-4 shrink-0 items-center justify-center text-accent">
                    {selected ? (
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

export default function PublicNodeSwitcher({ current }: { current: StatusNode }) {
  const cache = useOverviewCache();
  const [directory, setDirectory] = useState<StatusDirectoryNode[] | null>(null);
  const [loading, setLoading] = useState(true);
  const [, report] = useToastFeedback('error', 'status-directory');
  const [refresh, setRefresh] = useState(0);
  // biome-ignore lint/correctness/useExhaustiveDependencies: Opening the directory requests a fresh snapshot.
  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    readStatusDirectory(controller.signal)
      .then((value) => {
        if (!controller.signal.aborted) {
          cache?.checkDirectory(value);
          setDirectory(value);
          report('');
        }
      })
      .catch((cause) => {
        if (controller.signal.aborted) return;
        if (statusAccessLost(cause)) {
          cache?.clear();
          setDirectory(null);
        }
        report('公开节点列表读取失败，请重新打开切换器。');
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [report, refresh, cache]);
  return (
    <PublicNodeSwitcherMenu
      current={current}
      directory={directory}
      loading={loading}
      onOpen={() => setRefresh((n) => n + 1)}
    />
  );
}

export function PublicNodeSwitcherMenu({
  current,
  directory,
  loading = false,
  onOpen,
}: {
  current: StatusNode;
  directory: StatusDirectoryNode[] | null;
  loading?: boolean;
  onOpen: () => void;
}) {
  const listboxId = useId();
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const [onlineOnly, setOnlineOnly] = useState(false);
  const [activeId, setActiveId] = useState<string | null>(null);

  const searchInputRef = useRef<HTMLInputElement | null>(null);
  const optionRefs = useRef(new Map<string, HTMLButtonElement>());

  const navigate = useNavigate();
  const { search, state } = useLocation();
  const region = statusRegion(current);

  const nodes = useMemo(
    () => directory?.map((item) => (item.id === current.id ? current : item)) ?? [],
    [directory, current],
  );

  const filtered = useMemo(
    () => filterPublicNodes(nodes, query, onlineOnly),
    [nodes, onlineOnly, query],
  );

  const activeIndex = resolveInitialPublicNodeIndex(filtered, activeId ?? current.id);

  const currentIndex = nodes.findIndex((item) => item.id === current.id);
  const prevNode =
    nodes.length > 1 && currentIndex >= 0
      ? nodes[(currentIndex - 1 + nodes.length) % nodes.length]
      : null;
  const nextNode =
    nodes.length > 1 && currentIndex >= 0 ? nodes[(currentIndex + 1) % nodes.length] : null;

  function goToNode(id: string) {
    setOpen(false);
    setQuery('');
    setActiveId(null);
    if (id !== current.id) {
      void navigate(`/status/${encodeURIComponent(id)}${search}`, {
        preventScrollReset: true,
        state,
      });
    }
  }

  function handleOpenChange(nextOpen: boolean) {
    setOpen(nextOpen);
    if (nextOpen) {
      setActiveId(null);
      onOpen();
      return;
    }
    setQuery('');
    setActiveId(null);
  }

  function registerOptionRef(id: string, element: HTMLButtonElement | null) {
    if (element) optionRefs.current.set(id, element);
    else optionRefs.current.delete(id);
  }

  function moveActive(delta: 1 | -1, focusButton: boolean) {
    if (filtered.length === 0) return;
    const next = nextPublicNodeActiveIndex(activeIndex, filtered.length, delta);
    const target = filtered[next];
    if (!target) return;
    setActiveId(target.id);
    const element = optionRefs.current.get(target.id);
    element?.scrollIntoView?.({ block: 'nearest' });
    if (focusButton) element?.focus();
  }

  function handleSearchKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.nativeEvent.isComposing || event.keyCode === 229) return;
    if (event.key === 'ArrowDown') {
      event.preventDefault();
      moveActive(1, false);
    } else if (event.key === 'ArrowUp') {
      event.preventDefault();
      moveActive(-1, false);
    } else if (event.key === 'Enter' && filtered.length > 0) {
      const target = filtered[activeIndex] ?? filtered[0];
      if (!target) return;
      event.preventDefault();
      goToNode(target.id);
    }
  }

  function handleListKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (event.key === 'ArrowDown') {
      event.preventDefault();
      moveActive(1, true);
    } else if (event.key === 'ArrowUp') {
      event.preventDefault();
      moveActive(-1, true);
    } else if (event.key === 'Home' && filtered.length > 0) {
      event.preventDefault();
      setActiveId(filtered[0].id);
      const element = optionRefs.current.get(filtered[0].id);
      element?.scrollIntoView?.({ block: 'nearest' });
      element?.focus();
    } else if (event.key === 'End' && filtered.length > 0) {
      event.preventDefault();
      const last = filtered.length - 1;
      setActiveId(filtered[last].id);
      const element = optionRefs.current.get(filtered[last].id);
      element?.scrollIntoView?.({ block: 'nearest' });
      element?.focus();
    }
  }

  const activeItem = activeIndex >= 0 ? filtered[activeIndex] : undefined;
  const activeOptionId = activeItem ? `${listboxId}-option-${activeItem.id}` : undefined;

  return (
    <div className="flex min-w-0 max-w-full items-center gap-1.5">
      <div className="min-w-0 max-w-full flex-1 sm:flex-initial sm:max-w-96">
        <Popover open={open} onOpenChange={handleOpenChange}>
          <PopoverTrigger asChild>
            <button
              type="button"
              className="group flex min-h-(--control-height-md) w-full max-w-full cursor-pointer items-center gap-2 rounded-(--radius-control) px-1 text-left font-title text-(length:--text-lg) text-foreground transition-colors duration-(--duration-fast) hover:border-border-strong hover:bg-(--button-secondary-hover) active:bg-surface-muted data-[state=open]:border-border-strong data-[state=open]:bg-surface-muted sm:w-72 sm:border sm:border-border sm:bg-(--button-secondary-background) sm:px-3 sm:font-ui sm:text-(length:--text-sm)"
              aria-label={`切换公开节点，当前 ${current.alias}，${current.online ? '在线' : '离线'}，${region}`}
            >
              <span
                aria-hidden="true"
                className={`hidden size-2 shrink-0 rounded-full sm:block ${onlineDotClass(current.online)}`}
              />
              <CountryFlag
                code={current.country}
                standalone
                className="shrink-0 max-[359px]:hidden! sm:hidden!"
              />
              <span className="flex min-w-0 flex-1 items-center gap-2">
                <span
                  className="min-w-0 font-medium max-sm:line-clamp-2 max-sm:wrap-anywhere max-sm:leading-tight sm:truncate"
                  title={current.alias}
                >
                  {current.alias}
                </span>
                {region && (
                  <span
                    className="hidden min-w-0 max-w-1/2 shrink-0 items-center text-(length:--text-xs) text-text-secondary sm:inline-flex"
                    title={region}
                  >
                    <CountryFlag code={current.country} className="mr-1 shrink-0" />
                    <span className="truncate">{region}</span>
                  </span>
                )}
              </span>
              <ChevronDown
                size={16}
                strokeWidth={1.75}
                className="shrink-0 text-text-muted transition-transform duration-(--duration-fast) ease-(--ease-standard) group-data-[state=open]:rotate-180 motion-reduce:transition-none"
                aria-hidden="true"
              />
            </button>
          </PopoverTrigger>
          <PopoverContent
            align="start"
            sideOffset={6}
            aria-label="切换公开节点"
            className="flex w-[min(22rem,calc(100vw-2rem))] flex-col scroll-pt-16 p-0!"
            onOpenAutoFocus={(event) => focusSwitcher(event, searchInputRef.current)}
          >
            <div className="sticky top-0 z-1 shrink-0 flex items-center gap-2 border-b border-border-subtle bg-surface-raised p-2.5">
              <div className="min-w-0 flex-1">
                <SearchField
                  ref={searchInputRef}
                  label="搜索公开节点"
                  hideLabel
                  placeholder="搜索节点"
                  role="combobox"
                  aria-expanded={open}
                  aria-controls={listboxId}
                  aria-activedescendant={activeOptionId}
                  aria-autocomplete="list"
                  value={query}
                  onValueChange={(value) => {
                    setActiveId(null);
                    setQuery(value);
                  }}
                  onKeyDown={handleSearchKeyDown}
                />
              </div>
              <button
                type="button"
                aria-pressed={onlineOnly}
                onClick={() => {
                  setActiveId(null);
                  setOnlineOnly((value) => !value);
                }}
                className={`inline-flex min-h-(--control-height-md) shrink-0 cursor-pointer items-center gap-1.5 rounded-(--radius-control) border px-2.5 text-(length:--text-xs) font-medium transition-colors duration-(--duration-fast) ${
                  onlineOnly
                    ? 'border-(--table-row-selected-border) bg-(--table-row-selected) text-foreground'
                    : 'border-border bg-transparent text-text-secondary hover:border-border-strong hover:bg-(--navigation-hover) hover:text-foreground'
                }`}
              >
                <span
                  aria-hidden="true"
                  className={`size-1.5 shrink-0 rounded-full ${onlineOnly ? 'bg-success' : 'bg-text-muted'}`}
                />
                仅看在线
              </button>
            </div>
            <PublicNodeSwitcherList
              listboxId={listboxId}
              directory={directory}
              nodes={nodes}
              filtered={filtered}
              currentId={current.id}
              query={query}
              onlineOnly={onlineOnly}
              loading={loading}
              activeIndex={activeIndex}
              onActiveIndexChange={(index) => {
                setActiveId(filtered[index].id);
              }}
              onSelect={goToNode}
              onRetry={onOpen}
              onClearFilter={() => {
                setActiveId(null);
                setQuery('');
                setOnlineOnly(false);
                searchInputRef.current?.focus();
              }}
              onListKeyDown={handleListKeyDown}
              registerOptionRef={registerOptionRef}
            />
          </PopoverContent>
        </Popover>
      </div>

      {prevNode && nextNode && (
        <div
          className="hidden items-center gap-1 sm:inline-flex"
          role="group"
          aria-label="相邻节点"
        >
          <button
            type="button"
            aria-label={`上一节点：${prevNode.alias}`}
            title={`上一节点：${prevNode.alias}`}
            onClick={() => goToNode(prevNode.id)}
            className="inline-grid size-(--control-height-md) shrink-0 cursor-pointer place-items-center rounded-(--radius-control) border border-border bg-(--button-secondary-background) text-foreground transition-colors duration-(--duration-fast) hover:border-border-strong hover:bg-(--button-secondary-hover) active:bg-surface-muted"
          >
            <ChevronLeft size={16} strokeWidth={1.75} aria-hidden="true" />
          </button>
          <button
            type="button"
            aria-label={`下一节点：${nextNode.alias}`}
            title={`下一节点：${nextNode.alias}`}
            onClick={() => goToNode(nextNode.id)}
            className="inline-grid size-(--control-height-md) shrink-0 cursor-pointer place-items-center rounded-(--radius-control) border border-border bg-(--button-secondary-background) text-foreground transition-colors duration-(--duration-fast) hover:border-border-strong hover:bg-(--button-secondary-hover) active:bg-surface-muted"
          >
            <ChevronRight size={16} strokeWidth={1.75} aria-hidden="true" />
          </button>
        </div>
      )}
    </div>
  );
}
