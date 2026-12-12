import { Check, ChevronDown, CornerDownLeft, Loader2 } from 'lucide-react';
import { type KeyboardEvent, useEffect, useId, useMemo, useRef, useState } from 'react';
import { useLocation, useNavigate } from 'react-router';
import {
  getNode,
  listAllNodes,
  type NodeRecord,
  nodeKind,
  nodeRegion,
  nodeState,
} from '@/api/nodes';
import { Button } from '@/components/arc/button/button';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/arc/popover/popover';
import { SearchField } from '@/components/arc/search-field/search-field';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { CountryFlag } from '@/components/country-flag';
import EmptyStates from '@/components/empty-states';
import InitialSkeleton from '@/components/initial-skeleton';
import { useRealtimeConnection } from '@/hooks/realtime';
import { focusSwitcher, useSwitcherList } from '@/hooks/use-switcher-list';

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

export function filterSwitcherNodes(items: NodeRecord[], query: string): NodeRecord[] {
  const keyword = query.trim().toLowerCase();
  if (!keyword) return items;
  return items.filter((item) => {
    const region = nodeRegion(item.location);
    const categories = item.categories?.map((c) => c.name).join(' ') ?? '';
    return (
      item.name.toLowerCase().includes(keyword) ||
      item.id.toLowerCase().includes(keyword) ||
      nodeKind(item.kind).toLowerCase().includes(keyword) ||
      region.toLowerCase().includes(keyword) ||
      (item.location?.country_code ?? '').toLowerCase().includes(keyword) ||
      (item.domain ?? '').toLowerCase().includes(keyword) ||
      categories.toLowerCase().includes(keyword)
    );
  });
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
  const list = useSwitcherList(
    resolveInitialNodeIndex(filteredNodes, currentNode?.id),
    activeIndex,
  );
  const hasKeyword = Boolean(query.trim());

  if (nodes === null && loading) {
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
          variant={hasKeyword ? 'no-results' : 'empty'}
          title={hasKeyword ? '没有匹配的节点' : '暂无可切换的节点'}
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
    ? '正在同步列表…'
    : hasKeyword
      ? `匹配 ${filteredNodes.length} 个节点`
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
        {filteredNodes.length > 1 && (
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
          aria-label="节点列表"
          className="space-y-1"
          onKeyDown={onListKeyDown}
        >
          {filteredNodes.map((item, index) => {
            const current = item.id === currentNode?.id;
            const displayed = current && currentNode ? currentNode : item;
            const active = index === activeIndex;
            const isSwitching = switchingId === item.id;
            const dimmed = switchingId !== null && !isSwitching;
            const region = nodeRegion(displayed.location);
            const displayName = displayed.name || displayed.id;
            const stateLabel = nodeState(displayed.state);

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
                aria-label={`${displayName}，${stateLabel}，${nodeKind(displayed.kind)}，${region}${current ? '，当前节点' : ''}`}
                disabled={switchingId !== null}
                onMouseEnter={() => onActiveIndexChange(index)}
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
                      title={`${nodeKind(displayed.kind)} ${region}`}
                    >
                      <span className="shrink-0">{nodeKind(displayed.kind)}</span>
                      <span className="inline-flex min-w-0 items-center">
                        <CountryFlag
                          code={displayed.location?.country_code}
                          className="mr-1 shrink-0"
                        />
                        <span className="truncate">{region}</span>
                      </span>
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
      </div>
    </div>
  );
}

export default function NodeSwitcher({
  node,
  missing,
}: {
  node: NodeRecord | null;
  missing: boolean;
}) {
  const listboxId = useId();
  const [open, setOpen] = useState(false);
  const [revision, setRevision] = useState(0);
  const [query, setQuery] = useState('');
  const [nodes, setNodes] = useState<NodeRecord[] | null>(null);
  const [loading, setLoading] = useState(false);
  const [switchingId, setSwitchingId] = useState<string | null>(null);
  const [activeIndex, setActiveIndex] = useState(-1);

  const switchingRef = useRef<AbortController | null>(null);
  const searchInputRef = useRef<HTMLInputElement | null>(null);
  const optionRefs = useRef(new Map<string, HTMLButtonElement>());
  const userNavigatedRef = useRef(false);

  const { toast } = useToastStack();
  const navigate = useNavigate();
  const { generation } = useRealtimeConnection();
  const { search } = useLocation();

  useEffect(() => () => switchingRef.current?.abort(), []);

  const filteredNodes = useMemo(
    () => (nodes ? filterSwitcherNodes(nodes, query) : []),
    [nodes, query],
  );

  useEffect(() => {
    if (!open) return;
    void revision;
    const controller = new AbortController();
    setLoading(true);
    listAllNodes(controller.signal, false)
      .then((items) => {
        if (controller.signal.aborted) return;
        setNodes(items);
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted) return;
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
    return () => controller.abort();
  }, [open, revision, toast]);

  useEffect(() => {
    if (!open) return;
    setActiveIndex((previous) => {
      if (!userNavigatedRef.current) {
        return resolveInitialNodeIndex(filteredNodes, node?.id);
      }
      if (filteredNodes.length === 0) return -1;
      return Math.min(Math.max(previous, 0), filteredNodes.length - 1);
    });
  }, [filteredNodes, node?.id, open]);

  function handleOpenChange(next: boolean) {
    setOpen(next);
    if (next) {
      userNavigatedRef.current = false;
      if (nodes) {
        setActiveIndex(resolveInitialNodeIndex(nodes, node?.id));
      }
      return;
    }
    switchingRef.current?.abort();
    setQuery('');
    setActiveIndex(-1);
    userNavigatedRef.current = false;
  }

  function registerOptionRef(id: string, element: HTMLButtonElement | null) {
    if (element) optionRefs.current.set(id, element);
    else optionRefs.current.delete(id);
  }

  function moveActive(delta: 1 | -1, focusButton: boolean) {
    if (filteredNodes.length === 0) return;
    userNavigatedRef.current = true;
    const next = nextNodeActiveIndex(activeIndex, filteredNodes.length, delta);
    setActiveIndex(next);
    const target = filteredNodes[next];
    if (!target) return;
    const element = optionRefs.current.get(target.id);
    element?.scrollIntoView?.({ block: 'nearest' });
    if (focusButton) element?.focus();
  }

  async function switchNode(id: string) {
    switchingRef.current?.abort();
    const controller = new AbortController();
    switchingRef.current = controller;
    setSwitchingId(id);
    try {
      const nextNode = await getNode(id, controller.signal);
      if (controller.signal.aborted) return;
      await navigate(`/nodes/${encodeURIComponent(id)}${search}`, {
        state: { initialNode: nextNode, detailGeneration: generation },
        preventScrollReset: true,
      });
      setOpen(false);
    } catch (error) {
      if (!controller.signal.aborted) {
        toast({
          id: 'node-switcher',
          type: 'error',
          title: '未能切换节点',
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

  function selectNode(item: NodeRecord) {
    if (switchingId !== null) return;
    if (item.id === node?.id) {
      setOpen(false);
      return;
    }
    void switchNode(item.id);
  }

  function handleSearchKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.nativeEvent.isComposing || event.keyCode === 229) return;
    if (event.key === 'ArrowDown') {
      event.preventDefault();
      moveActive(1, false);
    } else if (event.key === 'ArrowUp') {
      event.preventDefault();
      moveActive(-1, false);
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
      moveActive(1, true);
    } else if (event.key === 'ArrowUp') {
      event.preventDefault();
      moveActive(-1, true);
    } else if (event.key === 'Home' && filteredNodes.length > 0) {
      event.preventDefault();
      userNavigatedRef.current = true;
      setActiveIndex(0);
      const element = optionRefs.current.get(filteredNodes[0].id);
      element?.scrollIntoView?.({ block: 'nearest' });
      element?.focus();
    } else if (event.key === 'End' && filteredNodes.length > 0) {
      event.preventDefault();
      const last = filteredNodes.length - 1;
      userNavigatedRef.current = true;
      setActiveIndex(last);
      const element = optionRefs.current.get(filteredNodes[last].id);
      element?.scrollIntoView?.({ block: 'nearest' });
      element?.focus();
    }
  }

  const name = node?.name || node?.id || (missing ? '节点不可用' : '正在读取节点');
  const region = nodeRegion(node?.location);
  const activeItem = activeIndex >= 0 ? filteredNodes[activeIndex] : undefined;
  const activeOptionId = activeItem ? `${listboxId}-option-${activeItem.id}` : undefined;

  return (
    <div className="min-w-0 max-w-full sm:max-w-96">
      <Popover open={open} onOpenChange={handleOpenChange}>
        <PopoverTrigger asChild>
          <button
            type="button"
            className="group flex max-sm:gap-1 max-sm:px-2 max-[22.5rem]:px-1 min-h-(--control-height-md) w-full max-w-full cursor-pointer items-center gap-2 rounded-(--radius-control) border border-border bg-(--button-secondary-background) px-3 text-left text-(length:--text-sm) text-foreground transition-colors duration-(--duration-fast) hover:border-border-strong hover:bg-(--button-secondary-hover) active:bg-surface-muted data-[state=open]:border-border-strong data-[state=open]:bg-surface-muted lg:w-72"
            aria-label={`切换节点，当前${name}，${node ? nodeState(node.state) : '状态未知'}，${region}`}
          >
            <StatusDot state={node?.state} />
            <span className="flex min-w-0 flex-1 items-center gap-2">
              <span
                className="min-w-0 font-medium max-sm:line-clamp-2 max-sm:wrap-anywhere max-sm:leading-tight sm:truncate"
                title={name}
              >
                {name}
              </span>
              {region && (
                <span
                  className="hidden min-w-0 shrink items-center text-(length:--text-xs) text-text-secondary sm:inline-flex"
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
        >
          <div className="sticky top-0 z-1 shrink-0 border-b border-border-subtle bg-surface-raised p-2.5">
            <SearchField
              ref={searchInputRef}
              label="快速筛选节点"
              hideLabel
              placeholder="搜索名称、地区或类型"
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
          <NodeSwitcherList
            listboxId={listboxId}
            nodes={nodes}
            filteredNodes={filteredNodes}
            currentNode={node}
            query={query}
            loading={loading}
            activeIndex={activeIndex}
            switchingId={switchingId}
            onActiveIndexChange={(index) => {
              userNavigatedRef.current = true;
              setActiveIndex(index);
            }}
            onSelect={selectNode}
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
