import { Check, ChevronDown, CornerDownLeft, Loader2 } from 'lucide-react';
import {
  type KeyboardEvent,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { useLocation, useNavigate } from 'react-router';
import { ApiError } from '@/api/client';
import { listAllNodes, type NodeRecord, nodeKind, nodeRegion, nodeState } from '@/api/nodes';
import { Button } from '@/components/arc/button/button';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/arc/popover/popover';
import { SearchField } from '@/components/arc/search-field/search-field';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { CountryFlag } from '@/components/country-flag';
import EmptyStates from '@/components/empty-states';
import InitialSkeleton from '@/components/initial-skeleton';
import ScrollListEnd from '@/components/scroll-list-end';
import { useNodeSnapshots } from '@/hooks/session-snapshots-context';
import { focusSwitcher, useSwitcherList } from '@/hooks/use-switcher-list';
import { formatRegionCode } from '@/utils/ip-region';

const batchSize = 30;

function stateDotClass(state?: string): string {
  if (state === 'online') return 'bg-success';
  if (state === 'pending' || state === 'degraded') return 'bg-warning';
  if (state === 'offline') return 'bg-danger';
  return 'bg-text-muted';
}

function stateTextClass(state?: string): string {
  if (state === 'online') return 'text-(--status-positive-text)';
  if (state === 'pending' || state === 'degraded') return 'text-(--status-warning-text)';
  if (state === 'offline') return 'text-(--status-negative-text)';
  return 'text-text-muted';
}

function StatusDot({ state }: { state?: string }) {
  return (
    <span aria-hidden="true" className={`size-2 shrink-0 rounded-full ${stateDotClass(state)}`} />
  );
}

function matchingAddress(item: NodeRecord, keyword: string) {
  if (!keyword) return;
  return [item.domain, item.inventory?.public_ipv4, item.inventory?.public_ipv6].find((value) =>
    value?.toLowerCase().includes(keyword),
  );
}

export function filterSwitcherNodes(items: NodeRecord[], query: string): NodeRecord[] {
  const keyword = query.trim().toLowerCase();
  if (!keyword) return items;
  const exact: NodeRecord[] = [];
  const matches: NodeRecord[] = [];
  for (const item of items) {
    const name = item.name.toLowerCase();
    const id = item.id.toLowerCase();
    const address = matchingAddress(item, keyword);
    // Pasting a complete IP must put .2 ahead of .20, even when .20 is current.
    if (name === keyword || id === keyword || address?.toLowerCase() === keyword) {
      exact.push(item);
      continue;
    }
    const region = nodeRegion(item.location);
    const categories = item.categories?.map((c) => c.name).join(' ') ?? '';
    if (
      name.includes(keyword) ||
      id.includes(keyword) ||
      address ||
      nodeKind(item.kind).toLowerCase().includes(keyword) ||
      nodeState(item.state).includes(keyword) ||
      region.toLowerCase().includes(keyword) ||
      formatRegionCode(item.location?.country_code).toLowerCase().includes(keyword) ||
      categories.toLowerCase().includes(keyword)
    )
      matches.push(item);
  }
  return exact.concat(matches);
}

export function nextNodeActiveIndex(current: number, total: number, delta: 1 | -1): number {
  if (total <= 0) return -1;
  if (current < 0 || current >= total) return delta > 0 ? 0 : total - 1;
  return (current + delta + total) % total;
}

export function resolveInitialNodeIndex(items: NodeRecord[], currentNodeId?: string): number {
  if (items.length === 0) return -1;
  if (currentNodeId) {
    const idx = items.findIndex((item) => item.id === currentNodeId);
    if (idx >= 0) return idx;
  }
  return 0;
}

export interface NodeSwitcherListProps {
  listboxId: string;
  nodes: NodeRecord[] | null;
  filteredNodes: NodeRecord[];
  currentNode: NodeRecord | null;
  query: string;
  loading: boolean;
  activeIndex: number;
  switchingId: string | null;
  onActiveIndexChange: (index: number) => void;
  onSelect: (item: NodeRecord) => void;
  onRetry: () => void;
  onClearSearch: () => void;
  onListKeyDown?: (event: KeyboardEvent<HTMLDivElement>) => void;
  registerOptionRef?: (id: string, node: HTMLButtonElement | null) => void;
}

export function NodeSwitcherList({
  listboxId,
  nodes,
  filteredNodes,
  currentNode,
  query,
  loading,
  activeIndex,
  switchingId,
  onActiveIndexChange,
  onSelect,
  onRetry,
  onClearSearch,
  onListKeyDown,
  registerOptionRef,
}: NodeSwitcherListProps) {
  const keyword = query.trim().toLowerCase();
  const initialIndex = resolveInitialNodeIndex(
    filteredNodes,
    keyword ? undefined : currentNode?.id,
  );
  const list = useSwitcherList(initialIndex, activeIndex);
  const [limit, setLimit] = useState(batchSize);
  const visibleCount = Math.max(limit, initialIndex + 1, activeIndex + 1);
  if (visibleCount > limit) setLimit(visibleCount);

  if (loading && !filteredNodes.length) {
    return (
      <div className="p-3">
        <InitialSkeleton label="正在读取节点" lines={4} />
      </div>
    );
  }

  if (nodes === null) {
    return (
      <div className="p-3">
        <EmptyStates
          headingLevel={3}
          compact
          variant="unknown"
          title="节点列表尚未读取"
          action={
            <Button variant="secondary" size="sm" onClick={onRetry}>
              重新加载
            </Button>
          }
        />
      </div>
    );
  }

  if (filteredNodes.length === 0) {
    return (
      <div className="p-3">
        <EmptyStates
          headingLevel={3}
          compact
          variant={keyword ? 'no-results' : 'empty'}
          title={keyword ? '没有匹配的节点' : '暂无可切换的节点'}
          action={
            keyword ? (
              <Button variant="secondary" size="sm" onClick={onClearSearch}>
                清除筛选
              </Button>
            ) : undefined
          }
        />
      </div>
    );
  }

  const summaryText = keyword ? `匹配 ${filteredNodes.length} 个节点` : `共 ${nodes.length} 个节点`;

  return (
    <div className="flex min-h-0 min-w-0 flex-col">
      <div className="flex shrink-0 items-center justify-between gap-2 px-3.5 pt-2 pb-1 text-(length:--text-xs) text-text-secondary">
        <span className="inline-flex min-w-0 items-center gap-1.5 truncate tabular-nums">
          {loading && (
            <Loader2
              size={12}
              strokeWidth={1.75}
              className="shrink-0 animate-spin motion-reduce:animate-none"
              aria-hidden="true"
            />
          )}
          <span role="status" className="truncate">
            {summaryText}
          </span>
        </span>
        {filteredNodes.length > 1 && (
          <span className="hidden shrink-0 sm:inline" aria-hidden="true">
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
          aria-label="节点列表"
          className="space-y-1"
          onKeyDown={onListKeyDown}
        >
          {filteredNodes.slice(0, visibleCount).map((item, index) => {
            const current = item.id === currentNode?.id;
            const displayed = current && currentNode ? currentNode : item;
            const active = index === activeIndex;
            const isSwitching = switchingId === item.id;
            const dimmed = switchingId !== null && !isSwitching;
            const region = displayed.location?.country_code ? nodeRegion(displayed.location) : '';
            const address = matchingAddress(item, keyword);
            const displayName = displayed.name || displayed.id;
            const stateLabel = nodeState(displayed.state);

            const rowToneClass = active
              ? 'border-(--accent-strong) bg-(--table-row-selected)'
              : 'border-transparent bg-transparent hover:bg-(--navigation-hover)';

            return (
              <button
                key={item.id}
                ref={(node) => registerOptionRef?.(item.id, node)}
                id={`${listboxId}-option-${item.id}`}
                type="button"
                role="option"
                tabIndex={active ? 0 : -1}
                aria-posinset={index + 1}
                aria-setsize={filteredNodes.length}
                data-active={active ? 'true' : undefined}
                aria-selected={current}
                aria-current={current ? 'page' : undefined}
                aria-label={[
                  displayName,
                  stateLabel,
                  nodeKind(displayed.kind),
                  region,
                  address,
                  current && '当前节点',
                ]
                  .filter(Boolean)
                  .join('，')}
                disabled={switchingId !== null}
                onMouseMove={() => {
                  if (!active) onActiveIndexChange(index);
                }}
                onFocus={() => onActiveIndexChange(index)}
                onClick={() => onSelect(item)}
                className={`flex min-h-13 w-full cursor-pointer items-center justify-between gap-3 rounded-(--radius-control) border px-2.5 py-2 text-left transition-colors duration-(--duration-instant) disabled:cursor-wait ${rowToneClass} ${dimmed ? 'opacity-55' : ''}`}
              >
                <span className="flex min-w-0 flex-1 items-center gap-2.5">
                  <StatusDot state={displayed.state} />
                  <span className="min-w-0 flex-1 space-y-0.5">
                    <span
                      className="block wrap-anywhere text-(length:--text-sm) font-medium text-foreground sm:truncate"
                      title={displayName}
                    >
                      {displayName}
                    </span>
                    <span
                      className="flex min-w-0 items-center gap-2 text-(length:--text-xs) text-text-secondary"
                      title={address || `${nodeKind(displayed.kind)} ${region}`.trim()}
                    >
                      {address ? (
                        <span className="font-mono wrap-anywhere">{address}</span>
                      ) : (
                        <>
                          <span className="shrink-0">{nodeKind(displayed.kind)}</span>
                          {region && (
                            <span className="inline-flex min-w-0 items-center">
                              <CountryFlag
                                code={displayed.location?.country_code}
                                className="mr-1 shrink-0"
                              />
                              <span className="truncate">{region}</span>
                            </span>
                          )}
                        </>
                      )}
                    </span>
                  </span>
                </span>

                <span className="flex shrink-0 items-center gap-2">
                  <span
                    className={`text-(length:--text-xs) font-medium ${stateTextClass(displayed.state)}`}
                  >
                    {stateLabel}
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
        {visibleCount < filteredNodes.length && (
          <ScrollListEnd list={{ loadMore: () => setLimit(visibleCount + batchSize) }} />
        )}
      </div>
    </div>
  );
}

export default function NodeSwitcher({
  node,
  missing,
  loading: readingNode = true,
}: {
  node: NodeRecord | null;
  missing: boolean;
  loading?: boolean;
}) {
  const snapshots = useNodeSnapshots();
  const listboxId = useId();
  const [open, setOpen] = useState(false);
  const [revision, setRevision] = useState(0);
  const [query, setQuery] = useState('');
  const [nodes, setNodes] = useState<NodeRecord[] | null>(null);
  const [loading, setLoading] = useState(false);
  const [switchingId, setSwitchingId] = useState<string | null>(null);
  const [activeId, setActiveId] = useState<string | null>(null);

  const searchInputRef = useRef<HTMLInputElement | null>(null);
  const optionRefs = useRef(new Map<string, HTMLButtonElement>());
  const keyboardTarget = useRef<{ id: string; focus: boolean } | null>(null);

  const { toast, dismiss } = useToastStack();
  const navigate = useNavigate();
  const { search, state } = useLocation();

  const filteredNodes = useMemo(
    () => (nodes ? filterSwitcherNodes(nodes, query) : []),
    [nodes, query],
  );
  const activeIndex = resolveInitialNodeIndex(
    filteredNodes,
    activeId ?? (query.trim() ? undefined : node?.id),
  );

  useEffect(() => {
    if (!open) return;
    void revision;
    const controller = new AbortController();
    const version = snapshots.version;
    setLoading(true);
    listAllNodes(controller.signal, true, 100)
      .then((items) => {
        if (controller.signal.aborted) return;
        if (version !== snapshots.version) {
          setNodes(null);
          return;
        }
        snapshots.saveList(items, version);
        setNodes(items);
        dismiss('node-switcher');
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted) return;
        if (error instanceof ApiError && (error.status === 401 || error.status === 403)) {
          setNodes(null);
        }
        toast({
          id: 'node-switcher',
          type: 'error',
          title: '未能读取节点列表',
          description: error instanceof Error ? error.message : '请重新读取节点列表。',
          action: {
            label: '重试',
            onClick: () => setRevision((v) => v + 1),
          },
        });
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => {
      controller.abort();
      dismiss('node-switcher');
    };
  }, [open, revision, snapshots, toast, dismiss]);

  // A keyboard jump can reveal a row outside the currently rendered batch.
  const activeItem = filteredNodes[activeIndex];
  useLayoutEffect(() => {
    const target = keyboardTarget.current;
    if (!target || target.id !== activeItem?.id) return;
    const element = optionRefs.current.get(target.id);
    element?.scrollIntoView({ block: 'nearest' });
    if (target.focus) element?.focus({ preventScroll: true });
  }, [activeItem]);

  function handleOpenChange(next: boolean) {
    setOpen(next);
    if (!next) return;
    setActiveId(null);
    setQuery('');
    keyboardTarget.current = null;
    setNodes(snapshots.list() ?? null);
    setLoading(true);
  }

  function registerOptionRef(id: string, element: HTMLButtonElement | null) {
    if (element) optionRefs.current.set(id, element);
    else optionRefs.current.delete(id);
  }

  function moveActive(index: number, focus: boolean) {
    const target = filteredNodes[index];
    if (!target) return;
    keyboardTarget.current = { id: target.id, focus };
    setActiveId(target.id);
  }

  async function switchNode(id: string) {
    setSwitchingId(id);
    try {
      await navigate(`/nodes/${encodeURIComponent(id)}${search}`, {
        state: { listReturn: state?.listReturn },
      });
      handleOpenChange(false);
    } finally {
      setSwitchingId(null);
    }
  }

  function selectNode(item: NodeRecord) {
    if (switchingId !== null) return;
    if (item.id === node?.id) {
      handleOpenChange(false);
      return;
    }
    void switchNode(item.id);
  }

  function handleSearchKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.nativeEvent.isComposing || event.keyCode === 229) return;
    if (event.key === 'ArrowDown') {
      event.preventDefault();
      moveActive(nextNodeActiveIndex(activeIndex, filteredNodes.length, 1), false);
    } else if (event.key === 'ArrowUp') {
      event.preventDefault();
      moveActive(nextNodeActiveIndex(activeIndex, filteredNodes.length, -1), false);
    } else if (event.key === 'Enter' && filteredNodes.length > 0) {
      const target = filteredNodes[activeIndex] ?? filteredNodes[0];
      if (!target) return;
      event.preventDefault();
      selectNode(target);
    }
  }

  function handleListKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (event.key === 'ArrowDown') {
      event.preventDefault();
      moveActive(nextNodeActiveIndex(activeIndex, filteredNodes.length, 1), true);
    } else if (event.key === 'ArrowUp') {
      event.preventDefault();
      moveActive(nextNodeActiveIndex(activeIndex, filteredNodes.length, -1), true);
    } else if (event.key === 'Home' && filteredNodes.length > 0) {
      event.preventDefault();
      moveActive(0, true);
    } else if (event.key === 'End' && filteredNodes.length > 0) {
      event.preventDefault();
      moveActive(filteredNodes.length - 1, true);
    }
  }

  const name =
    node?.name ||
    node?.id ||
    (missing ? '节点不可用' : readingNode ? '正在读取节点' : '节点尚未读取');
  const region = node?.location?.country_code ? nodeRegion(node.location) : '';
  const activeOptionId = activeItem ? `${listboxId}-option-${activeItem.id}` : undefined;

  return (
    <div className="min-w-0 max-w-full sm:max-w-96">
      <Popover open={open} onOpenChange={handleOpenChange}>
        <PopoverTrigger asChild>
          <button
            type="button"
            className="group flex max-sm:gap-1 max-sm:px-2 max-[22.5rem]:px-1 min-h-(--control-height-md) w-full max-w-full cursor-pointer items-center gap-2 rounded-(--radius-control) border border-text-muted bg-(--button-secondary-background) px-3 text-left text-(length:--text-sm) text-foreground transition-colors duration-(--duration-fast) hover:border-(--accent-strong) hover:bg-(--button-secondary-hover) active:bg-surface-muted data-[state=open]:border-(--accent-strong) data-[state=open]:bg-surface-muted lg:w-72"
            aria-label={
              node
                ? ['切换节点', `当前${name}`, nodeState(node.state), region]
                    .filter(Boolean)
                    .join('，')
                : `切换节点，${name}`
            }
          >
            {node && <StatusDot state={node.state} />}
            <span className="flex min-w-0 flex-1 items-center gap-2">
              <span
                className="min-w-0 font-medium max-sm:line-clamp-2 max-sm:text-balance max-sm:wrap-anywhere max-sm:leading-tight sm:truncate"
                title={name}
              >
                {name}
              </span>
              {region && (
                <span
                  className="hidden min-w-0 max-w-1/2 shrink-0 items-center text-(length:--text-xs) text-text-secondary sm:inline-flex"
                  title={region}
                >
                  <CountryFlag code={node?.location?.country_code} className="mr-1 shrink-0" />
                  <span className="truncate">{region}</span>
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
          aria-label="切换节点"
          className="flex w-[min(22rem,calc(100vw-2rem))] flex-col scroll-pt-16 p-0!"
          onOpenAutoFocus={(event) => focusSwitcher(event, searchInputRef.current)}
          onCloseAutoFocus={() => setNodes(null)}
        >
          <div className="sticky top-0 z-1 shrink-0 border-b border-border-subtle bg-surface-raised p-2.5 [&_:has(>input)]:border-text-muted! [&_:has(>input:focus)]:border-(--accent-strong)!">
            <SearchField
              ref={searchInputRef}
              label="快速筛选节点"
              hideLabel
              className="placeholder:text-text-secondary!"
              placeholder="搜索名称、地区或 IP"
              aria-description="支持名称、ID、地区、IP、域名、类型、状态、分组和标签"
              role="combobox"
              aria-expanded={open}
              aria-controls={listboxId}
              aria-activedescendant={activeOptionId}
              aria-autocomplete="list"
              value={query}
              onValueChange={(value) => {
                keyboardTarget.current = null;
                setActiveId(null);
                setQuery(value);
              }}
              onKeyDown={handleSearchKeyDown}
            />
          </div>
          <NodeSwitcherList
            key={query}
            listboxId={listboxId}
            nodes={nodes}
            filteredNodes={filteredNodes}
            currentNode={node}
            query={query}
            loading={loading}
            activeIndex={activeIndex}
            switchingId={switchingId}
            onActiveIndexChange={(index) => {
              if (index !== activeIndex) keyboardTarget.current = null;
              setActiveId(filteredNodes[index]?.id ?? null);
            }}
            onSelect={selectNode}
            onRetry={() => setRevision((v) => v + 1)}
            onClearSearch={() => {
              keyboardTarget.current = null;
              setActiveId(null);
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
