import {
  CheckSquare,
  CloudUpload,
  Ellipsis,
  Globe,
  ListFilter,
  RefreshCw,
  Server,
  Tag,
} from 'lucide-react';
import { useCallback, useDeferredValue, useMemo, useState } from 'react';
import { useOutletContext, useSearchParams } from 'react-router';
import type { Session } from '@/api/auth';
import { Button } from '@/components/arc/button/button';
import { type DropdownItem, DropdownMenu } from '@/components/arc/dropdown-menu/dropdown-menu';
import { ToolbarIconButton } from '@/components/arc/toolbar-icon-button/toolbar-icon-button';
import { Tooltip } from '@/components/arc/tooltip/tooltip';
import EmptyStates from '@/components/empty-states';
import {
  BatchCategoryBar,
  ClassificationDrawer,
  NodeCategoryPopover,
  useCategoryCatalog,
} from '@/components/node-classification';
import NodeInventory from '@/components/node-inventory';
import Pagination from '@/components/pagination';
import { GenerateEnrollment } from '@/components/registration/RegistrationDialogs';
import { useActiveStrip } from '@/hooks/use-active-strip';
import { useSharedClock } from '@/hooks/use-clock';
import { useOpenListItem } from '@/hooks/use-list-return';
import { type ListedNode, useNodes } from '@/hooks/use-nodes';
import { useUrlPage } from '@/hooks/use-url-page';
import AgentRollout from './components/AgentRollout';
import NodeFilterBar from './components/NodeFilterBar';
import NodeGroupedList from './components/NodeGroupedList';
import NodeInventoryTable from './components/NodeInventoryTable';
import RegistrationTokens from './components/RegistrationTokens';
import {
  clearNodeFilters,
  countNodeFacets,
  hasActiveNodeFilters,
  matchesNodeFilters,
  mergeCatalogCategories,
  type NodeFilterState,
  parseNodeFilters,
  serializeNodeFilters,
  sortNodes,
} from './node-filters';

const QUICK_STATES = [
  { value: 'online', label: '在线', dotClass: 'bg-success' },
  { value: 'offline', label: '离线', dotClass: 'bg-danger' },
  { value: 'pending', label: '待注册', dotClass: 'bg-warning' },
  { value: 'disabled', label: '已禁用', dotClass: 'bg-text-muted' },
] as const;

export default function NodesPage() {
  const data = useNodes();
  const openItem = useOpenListItem();
  const session = useOutletContext<Session>();
  const admin = session.user.role === 'admin';
  const catalogState = useCategoryCatalog(true);
  const [searchParams, setSearchParams] = useSearchParams();
  const { pageIndex, pageSize, write } = useUrlPage(50);
  const [selectedIds, setSelectedIds] = useState<string[]>([]);
  const [batchMode, setBatchMode] = useState(false);
  const [catalogOpen, setCatalogOpen] = useState(false);
  const [rolloutOpen, setRolloutOpen] = useState(false);
  const [tokensOpen, setTokensOpen] = useState(false);
  const now = useSharedClock(60_000);
  const createRequested = admin && searchParams.get('create') === '1';
  const handleCreateHandled = useCallback(() => {
    setSearchParams(
      (current) => {
        if (!current.has('create')) return current;
        const next = new URLSearchParams(current);
        next.delete('create');
        return next;
      },
      { replace: true, preventScrollReset: true },
    );
  }, [setSearchParams]);

  const filters = useMemo(() => parseNodeFilters(searchParams), [searchParams]);
  const deferredQuery = useDeferredValue(filters.query);
  const deferredFilters = useMemo(
    () => (deferredQuery === filters.query ? filters : { ...filters, query: deferredQuery }),
    [filters, deferredQuery],
  );

  const updateFilters = useCallback(
    (next: NodeFilterState) => {
      const params = serializeNodeFilters(next);
      if (pageSize !== 50) params.set('pageSize', String(pageSize));
      setSearchParams(params, { replace: true, preventScrollReset: true });
    },
    [setSearchParams, pageSize],
  );

  const categories = useMemo(
    () => mergeCatalogCategories(catalogState.catalog?.items ?? [], data.nodes),
    [catalogState.catalog, data.nodes],
  );

  const counts = useMemo(
    () => countNodeFacets(data.nodes, categories, now),
    [data.nodes, categories, now],
  );

  const filteredNodes = useMemo(
    () =>
      sortNodes(
        data.nodes.filter((node) => matchesNodeFilters(node, deferredFilters, now)),
        deferredFilters.sort,
        now,
      ),
    [data.nodes, deferredFilters, now],
  );

  const pageNodes = filteredNodes.slice((pageIndex - 1) * pageSize, pageIndex * pageSize);
  const active = hasActiveNodeFilters(filters);
  const visibleSelectedNodes = useMemo(() => {
    const selectedSet = new Set(selectedIds);
    return filteredNodes.filter((node) => selectedSet.has(node.id));
  }, [filteredNodes, selectedIds]);
  const visibleSelectedIds = useMemo(
    () => visibleSelectedNodes.map((node) => node.id),
    [visibleSelectedNodes],
  );
  const pageKeys = new Set(pageNodes.map((node) => node.id));
  const selectedOnPage = visibleSelectedIds.filter((id) => pageKeys.has(id));
  const updatePageSelection = (next: string[]) =>
    setSelectedIds((previous) => [...previous.filter((id) => !pageKeys.has(id)), ...next]);
  const batchActive = admin && (batchMode || visibleSelectedNodes.length > 0);

  const toggleGroupFilter = useCallback(
    (groupId: string) => {
      updateFilters({
        ...filters,
        group: filters.group === groupId ? 'all' : groupId,
      });
    },
    [filters, updateFilters],
  );

  const toggleTagFilter = useCallback(
    (tagId: string) => {
      const base = filters.tags.filter((id) => id !== 'none');
      const next = base.includes(tagId) ? base.filter((id) => id !== tagId) : [...base, tagId];
      updateFilters({ ...filters, tags: next });
    },
    [filters, updateFilters],
  );

  const refreshAll = useCallback(() => {
    void data.refresh();
    void catalogState.refresh(true);
  }, [data, catalogState]);

  const openNodeDetails = useCallback(
    (node: ListedNode) => {
      void openItem(`/nodes/${encodeURIComponent(node.id)}`);
    },
    [openItem],
  );

  const exitBatchMode = useCallback(() => {
    setBatchMode(false);
    setSelectedIds([]);
  }, []);

  const handleNodesDeleted = useCallback((deletedIds: string[], hasFailures: boolean) => {
    const removed = new Set(deletedIds);
    setSelectedIds((prev) => prev.filter((id) => !removed.has(id)));
    setBatchMode(hasFailures);
  }, []);

  const renderCategoryEditor = useMemo(() => {
    if (!admin) return undefined;
    return (node: ListedNode) => (
      <NodeCategoryPopover
        session={session}
        node={node}
        catalog={catalogState.catalog}
        onCatalogChange={catalogState.setCatalog}
        onChange={refreshAll}
      />
    );
  }, [admin, session, catalogState.catalog, catalogState.setCatalog, refreshAll]);

  const adminMenuItems = useMemo<DropdownItem[]>(
    () => [
      {
        label: batchActive ? '退出批量选择' : '批量选择节点',
        icon: <CheckSquare size={16} strokeWidth={1.75} aria-hidden="true" />,
        disabled: !data.loaded || filteredNodes.length === 0,
        onSelect: () => {
          if (batchActive) {
            exitBatchMode();
          } else {
            setBatchMode(true);
          }
        },
      },
      {
        label: '分组与标签',
        icon: <Tag size={16} strokeWidth={1.75} aria-hidden="true" />,
        separatorBefore: true,
        onSelect: () => setCatalogOpen(true),
      },
      {
        label: '批量注册令牌',
        icon: <Server size={16} strokeWidth={1.75} aria-hidden="true" />,
        onSelect: () => setTokensOpen(true),
      },
      {
        label: 'Agent 分批升级',
        icon: <CloudUpload size={16} strokeWidth={1.75} aria-hidden="true" />,
        disabled: !data.loaded,
        onSelect: () => setRolloutOpen(true),
      },
      {
        label: '公开状态页',
        icon: <Globe size={16} strokeWidth={1.75} aria-hidden="true" />,
        separatorBefore: true,
        onSelect: () => void openItem('/nodes/public-status'),
      },
    ],
    [batchActive, data.loaded, exitBatchMode, filteredNodes.length, openItem],
  );

  const filtersDisabled = !data.loaded || data.nodes.length === 0;
  const allStatesSelected = filters.states.length === 0;
  const quickFilters = useActiveStrip(data.loaded ? filters.states.join(',') || 'all' : '');

  return (
    <div data-node-list="" className="min-w-0 space-y-4">
      <div className="flex flex-col gap-3 md:flex-row md:items-center md:justify-between">
        <div
          role="group"
          ref={quickFilters}
          aria-label="节点状态快捷筛选"
          className="flex w-full min-w-0 items-center gap-1 overflow-x-auto overscroll-x-contain py-1 text-(length:--text-xs) md:w-auto md:max-w-full"
        >
          <button
            type="button"
            aria-pressed={allStatesSelected}
            disabled={!data.loaded}
            onClick={() => updateFilters({ ...filters, states: [] })}
            className={`inline-flex shrink-0 items-center gap-1.5 rounded-(--radius-control) border-[1px] max-md:min-h-10 px-2.5 py-1.5 tabular-nums transition-colors duration-(--duration-fast) ease-(--ease-standard) disabled:opacity-50 motion-reduce:transition-none ${
              allStatesSelected
                ? 'border-(--table-row-selected-border) bg-(--accent-subtle) font-medium text-foreground'
                : 'border-transparent text-text-secondary hover:bg-surface-muted hover:text-foreground'
            }`}
          >
            <span>全部 {data.loaded ? data.nodes.length : '-'}</span>
          </button>
          {data.loaded &&
            QUICK_STATES.map((item) => {
              const singleSelected =
                filters.states.length === 1 && filters.states[0] === item.value;
              const pressed = filters.states.includes(item.value);
              return (
                <button
                  key={item.value}
                  type="button"
                  aria-pressed={pressed}
                  disabled={data.nodes.length === 0}
                  onClick={() =>
                    updateFilters({
                      ...filters,
                      states: singleSelected ? [] : [item.value],
                    })
                  }
                  className={`inline-flex shrink-0 items-center gap-1.5 rounded-(--radius-control) border-[1px] max-md:min-h-10 px-2.5 py-1.5 tabular-nums transition-colors duration-(--duration-fast) ease-(--ease-standard) disabled:opacity-50 motion-reduce:transition-none ${
                    pressed
                      ? 'border-(--table-row-selected-border) bg-(--accent-subtle) font-medium text-foreground'
                      : 'border-transparent text-text-secondary hover:bg-surface-muted hover:text-foreground'
                  }`}
                >
                  <span className={`size-1.5 rounded-full ${item.dotClass}`} aria-hidden="true" />
                  <span>
                    {item.label} {counts.states[item.value]}
                  </span>
                </button>
              );
            })}
        </div>

        <div className="flex w-full shrink-0 items-center gap-2 md:w-auto md:justify-end">
          <Tooltip content="刷新节点">
            <ToolbarIconButton
              disabled={data.loading}
              aria-label="刷新节点"
              aria-busy={data.loading || undefined}
              onClick={refreshAll}
            >
              <RefreshCw
                size={16}
                strokeWidth={1.75}
                className={data.loading ? 'animate-spin motion-reduce:animate-none' : undefined}
                aria-hidden="true"
              />
            </ToolbarIconButton>
          </Tooltip>
          {admin && (
            <DropdownMenu
              label="更多"
              icon={<Ellipsis size={16} strokeWidth={1.75} aria-hidden="true" />}
              items={adminMenuItems}
            />
          )}
          <div className="ml-auto md:ml-0">
            <GenerateEnrollment
              session={session}
              catalogState={catalogState}
              disabled={!admin}
              triggerLabel="添加节点"
              openRequest={createRequested}
              onOpenRequestHandled={handleCreateHandled}
              onCreated={data.created}
              onViewNodes={() => updateFilters(clearNodeFilters(filters))}
            />
          </div>
        </div>
      </div>

      <NodeFilterBar
        filters={filters}
        counts={counts}
        categories={categories}
        matchedCount={filteredNodes.length}
        totalCount={data.nodes.length}
        disabled={filtersDisabled}
        onChange={updateFilters}
      />

      <div className={batchActive ? 'pb-28 sm:pb-16' : undefined}>
        {filters.view === 'grouped' && data.loaded && filteredNodes.length > 0 ? (
          <NodeGroupedList
            observe={data.observe}
            nodes={pageNodes}
            categories={categories}
            loaded={data.loaded}
            loading={data.loading}
            selectable={admin}
            batchMode={batchActive}
            selectedKeys={selectedOnPage}
            onSelectionChange={updatePageSelection}
            onEnterBatchMode={() => setBatchMode(true)}
            onRowClick={openNodeDetails}
            onFilterByGroup={toggleGroupFilter}
            onFilterByTag={toggleTagFilter}
            renderCategoryEditor={renderCategoryEditor}
          />
        ) : filters.view === 'grouped' && data.loaded && filteredNodes.length === 0 ? (
          <section className="v-card">
            <EmptyStates
              headingLevel={3}
              compact
              variant={active ? 'no-results' : 'empty'}
              title={active ? '没有匹配的节点' : '暂无节点'}
              description={
                active
                  ? undefined
                  : admin
                    ? '添加节点后可查看资源与运行状态。'
                    : '请联系管理员添加节点。'
              }
              action={
                active ? (
                  <Button
                    variant="secondary"
                    onClick={() => updateFilters(clearNodeFilters(filters))}
                  >
                    <ListFilter size={16} aria-hidden="true" />
                    清除筛选
                  </Button>
                ) : undefined
              }
            />
          </section>
        ) : filters.view === 'table' ? (
          <NodeInventoryTable
            observe={data.observe}
            nodes={pageNodes}
            loaded={data.loaded}
            loading={data.loading}
            selectable={admin}
            selectedKeys={selectedOnPage}
            onSelectionChange={updatePageSelection}
            onRowClick={openNodeDetails}
            onFilterByGroup={toggleGroupFilter}
            renderCategoryEditor={renderCategoryEditor}
            emptyMessage={active ? '没有匹配的节点' : '暂无节点'}
            emptyState={{
              variant: active ? 'no-results' : 'empty',
              description: active
                ? undefined
                : admin
                  ? '添加节点后可查看资源与运行状态。'
                  : '请联系管理员添加节点。',
              action: active ? (
                <Button
                  variant="secondary"
                  onClick={() => updateFilters(clearNodeFilters(filters))}
                >
                  <ListFilter size={16} aria-hidden="true" />
                  清除筛选
                </Button>
              ) : undefined,
            }}
          />
        ) : (
          <NodeInventory
            observe={data.observe}
            nodes={pageNodes}
            loaded={data.loaded}
            loading={data.loading}
            selectable={admin}
            batchMode={batchActive}
            selectedKeys={selectedOnPage}
            onSelectionChange={updatePageSelection}
            onRowClick={openNodeDetails}
            onFilterByGroup={toggleGroupFilter}
            onFilterByTag={toggleTagFilter}
            renderCategoryEditor={renderCategoryEditor}
            emptyMessage={active ? '没有匹配的节点' : '暂无节点'}
            emptyState={{
              variant: active ? 'no-results' : 'empty',
              description: active
                ? undefined
                : admin
                  ? '添加节点后可查看资源与运行状态。'
                  : '请联系管理员添加节点。',
              action: active ? (
                <Button
                  variant="secondary"
                  onClick={() => updateFilters(clearNodeFilters(filters))}
                >
                  <ListFilter size={16} aria-hidden="true" />
                  清除筛选
                </Button>
              ) : undefined,
            }}
          />
        )}
        {data.loaded && (
          <div className="mt-4">
            <Pagination
              label="节点分页"
              page={pageIndex}
              pageSize={pageSize}
              total={filteredNodes.length}
              busy={data.loading}
              onPageChange={(index) => write(index)}
              onPageSizeChange={(size) => write(1, size)}
            />
          </div>
        )}
      </div>

      {admin && (
        <>
          <BatchCategoryBar
            open={batchActive}
            session={session}
            selectedNodes={visibleSelectedNodes}
            filteredCount={filteredNodes.length}
            catalog={catalogState.catalog}
            onCatalogChange={catalogState.setCatalog}
            onSelectAllFiltered={() =>
              setSelectedIds([...new Set([...selectedIds, ...filteredNodes.map((n) => n.id)])])
            }
            onClearSelection={() => setSelectedIds([])}
            onExitBatchMode={exitBatchMode}
            onChange={refreshAll}
            onDeleted={handleNodesDeleted}
          />
          <ClassificationDrawer
            open={catalogOpen}
            onOpenChange={setCatalogOpen}
            session={session}
            nodes={data.nodes}
            catalog={catalogState.catalog}
            onCatalogChange={catalogState.setCatalog}
            onChange={refreshAll}
            onFilterByCategory={(cat) => {
              if (cat.kind === 'group') {
                updateFilters({ ...filters, group: cat.id });
              } else {
                updateFilters({ ...filters, tags: [cat.id] });
              }
            }}
          />
          <AgentRollout
            open={rolloutOpen}
            onOpenChange={setRolloutOpen}
            session={session}
            nodes={data.nodes}
            categories={categories}
          />
          <RegistrationTokens
            open={tokensOpen}
            onOpenChange={setTokensOpen}
            session={session}
            catalogState={catalogState}
          />
        </>
      )}
    </div>
  );
}
