import { ChevronDown, Eye, X } from 'lucide-react';
import { useEffect, useMemo, useRef, useState } from 'react';
import { useOutletContext, useSearchParams } from 'react-router';
import type { Session } from '@/api/auth';
import { listAllNodes, type NodeListItem } from '@/api/nodes';
import { type TaskQueryFilters, taskFilters, taskOperations } from '@/api/tasks';
import { Button } from '@/components/arc/button/button';
import { Drawer, DrawerContent } from '@/components/arc/drawer/drawer';
import { Input } from '@/components/arc/input/input';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import { Select } from '@/components/arc/select/select';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import HistoryCleanupSettings from '@/components/history-cleanup-settings';
import { FilterSearch, MobileFilters } from '@/components/mobile-filters';
import Pagination from '@/components/pagination';
import { RefreshButton } from '@/components/refresh-button';
import { useDebouncedSearchParam, useQueryChoice } from '@/hooks/use-query-choice';
import { useUrlPage } from '@/hooks/use-url-page';
import TaskDetails from './components/TaskDetails';
import TaskMetrics from './components/TaskMetrics';
import TaskTable from './components/TaskTable';
import { isTaskID, useTasks } from './use-tasks';

const VALID_STATES = new Set(taskFilters.map((f) => f.value));
const VALID_OPERATIONS = new Set<string>(taskOperations.map((item) => item.value));
const TASK_WINDOWS = ['all', '1h', '24h', '7d', '30d'] as const;
type TaskWindow = (typeof TASK_WINDOWS)[number];

const WINDOW_LABELS: Record<TaskWindow, string> = {
  all: '全部时间',
  '1h': '近 1 小时',
  '24h': '近 24 小时',
  '7d': '近 7 天',
  '30d': '近 30 天',
};

const WINDOW_MS: Record<Exclude<TaskWindow, 'all'>, number> = {
  '1h': 60 * 60 * 1000,
  '24h': 24 * 60 * 60 * 1000,
  '7d': 7 * 24 * 60 * 60 * 1000,
  '30d': 30 * 24 * 60 * 60 * 1000,
};

export default function TasksPage() {
  const session = useOutletContext<Session>();
  const [params] = useSearchParams();
  const rawState = params.get('state') ?? 'all';
  const urlState = VALID_STATES.has(rawState) ? rawState : 'all';
  const { pageIndex, pageSize, write } = useUrlPage(50);
  const urlNode = params.get('node') ?? '';
  const rawOp = params.get('op') ?? '';
  const urlOp = VALID_OPERATIONS.has(rawOp) ? rawOp : '';
  const [urlWindow, setUrlWindow] = useQueryChoice<TaskWindow>('window', 'all', TASK_WINDOWS, [
    'pageIndex',
  ]);
  const [searchInput, setSearchInput, urlQ, discardSearchDraft] = useDebouncedSearchParam(
    'q',
    200,
    ['pageIndex'],
  );
  const [windowAnchor, setWindowAnchor] = useState(() => Date.now());
  const { toast, dismiss } = useToastStack();
  const [nodeRevision, setNodeRevision] = useState(0);
  const [nodes, setNodes] = useState<NodeListItem[] | null>(null);

  useEffect(() => {
    void nodeRevision;
    const controller = new AbortController();
    void listAllNodes(controller.signal, false)
      .then((items) => {
        if (controller.signal.aborted) return;
        setNodes(items);
        dismiss('task-node-options');
      })
      .catch(() => {
        if (!controller.signal.aborted) {
          toast({
            id: 'task-node-options',
            type: 'error',
            title: '节点筛选项读取失败，请重试。',
            action: { label: '重试', onClick: () => setNodeRevision((n) => n + 1) },
          });
        }
      });
    return () => controller.abort();
  }, [nodeRevision, toast, dismiss]);

  const nodeOptions = useMemo(() => {
    const list = [{ value: 'all', label: '全部节点' }];
    const seen = new Set<string>();
    for (const node of nodes ?? []) {
      seen.add(node.id);
      list.push({ value: node.id, label: node.name });
    }
    if (urlNode && !seen.has(urlNode)) {
      list.push({ value: urlNode, label: `节点 ${urlNode}` });
    }
    return list;
  }, [nodes, urlNode]);

  const operationOptions = useMemo(
    () => [
      { value: 'all', label: '全部操作' },
      ...taskOperations.map((item) => ({ value: item.value, label: item.label })),
    ],
    [],
  );

  const windowOptions = useMemo(
    () => TASK_WINDOWS.map((value) => ({ value, label: WINDOW_LABELS[value] })),
    [],
  );

  const filters = useMemo<TaskQueryFilters>(() => {
    const since =
      urlWindow === 'all' ? '' : new Date(windowAnchor - WINDOW_MS[urlWindow]).toISOString();
    return {
      node_id: urlNode,
      operation: urlOp,
      q: urlQ.trim(),
      since,
      until: '',
    };
  }, [urlNode, urlOp, urlQ, urlWindow, windowAnchor]);

  const hasAnyFilter =
    urlState !== 'all' ||
    Boolean(urlNode || urlOp || urlWindow !== 'all' || urlQ.trim() || searchInput.trim());

  const tasks = useTasks(urlState, pageIndex, pageSize, filters, urlWindow);

  function updateQueryParam(key: 'node' | 'op', value: string) {
    write(1, pageSize, { [key]: value === 'all' ? null : value });
  }

  function handleWindowChange(next: string) {
    const chosen = TASK_WINDOWS.find((item) => item === next) ?? 'all';
    setWindowAnchor(Date.now());
    setUrlWindow(chosen);
  }

  function handleRefresh() {
    if (urlWindow !== 'all') setWindowAnchor(Date.now());
    if (nodes === null) setNodeRevision((n) => n + 1);
    tasks.refresh();
  }

  function clearAllFilters() {
    discardSearchDraft();
    write(1, pageSize, { state: null, node: null, op: null, window: null, q: null });
  }
  const selected = params.get('task') ?? '';
  const open = isTaskID(selected);
  const taskInput = useRef<HTMLInputElement>(null);
  const lookupTrigger = useRef<HTMLButtonElement>(null);
  const [lookupExpanded, setLookupExpanded] = useState(false);
  useEffect(() => {
    if (lookupExpanded) taskInput.current?.focus();
  }, [lookupExpanded]);
  useEffect(() => {
    if (selected && !open) {
      toast({ id: 'task-id', type: 'error', title: '任务链接无效，请核对任务 ID。' });
    } else dismiss('task-id');
  }, [selected, open, toast, dismiss]);
  function setSelected(id: string) {
    write(pageIndex, pageSize, { task: id || null });
  }

  const trigger = useRef<HTMLElement | null>(null);

  return (
    <>
      <TaskMetrics summary={tasks.summary} stale={tasks.summaryStale} />
      <div className="space-y-2">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <fieldset
            disabled={tasks.loading}
            className="min-w-0 max-w-full overflow-x-auto disabled:opacity-50"
          >
            <SegmentedControl
              label="筛选任务状态"
              options={taskFilters}
              value={urlState}
              onValueChange={(value) =>
                write(1, pageSize, { state: value === 'all' ? null : value })
              }
            />
          </fieldset>
          <div className="ml-auto flex min-w-0 flex-wrap items-center justify-end gap-2 max-sm:w-full">
            <Button
              ref={lookupTrigger}
              type="button"
              variant="secondary"
              aria-expanded={lookupExpanded}
              aria-controls="task-lookup"
              className="mr-auto px-3! sm:hidden!"
              onClick={() => setLookupExpanded((shown) => !shown)}
            >
              按 ID 打开
              <ChevronDown
                size={16}
                aria-hidden="true"
                className={lookupExpanded ? 'rotate-180' : undefined}
              />
            </Button>
            <form
              id="task-lookup"
              className={`grid w-full min-w-0 grid-cols-[minmax(0,1fr)_auto] gap-2 max-sm:order-last sm:w-76 ${lookupExpanded ? '' : 'max-sm:hidden'}`}
              onKeyDown={(event) => {
                if (
                  event.key !== 'Escape' ||
                  event.nativeEvent.isComposing ||
                  !lookupTrigger.current?.offsetWidth
                )
                  return;
                setLookupExpanded(false);
                lookupTrigger.current.focus();
              }}
              onSubmit={(event) => {
                event.preventDefault();
                const id = taskInput.current?.value.trim() ?? '';
                if (!isTaskID(id)) {
                  toast({ id: 'task-id', type: 'error', title: '请输入有效的完整任务 ID。' });
                  taskInput.current?.focus();
                  return;
                }
                trigger.current = taskInput.current;
                setSelected(id);
              }}
            >
              <Input
                ref={taskInput}
                className="border-text-muted! placeholder:text-text-secondary! focus:border-accent-strong!"
                label="完整任务 ID"
                hideLabel
                placeholder="完整任务 ID"
                autoComplete="off"
                spellCheck={false}
                onChange={() => dismiss('task-id')}
              />
              <Button type="submit" variant="secondary" className="border-text-muted!">
                <span className="sm:hidden">打开任务</span>
                <span className="max-sm:hidden">按 ID 打开</span>
              </Button>
            </form>
            {session.user.role === 'admin' && (
              <HistoryCleanupSettings scope="tasks" session={session} />
            )}
            {pageIndex > 1 && tasks.pageFailed && (
              <Button variant="secondary" onClick={() => write(1, pageSize)}>
                返回第一页
              </Button>
            )}
            {hasAnyFilter && (
              <Button variant="secondary" disabled={tasks.loading} onClick={clearAllFilters}>
                <X size={16} aria-hidden="true" />
                清除筛选
              </Button>
            )}
            <RefreshButton
              label="刷新任务"
              loading={tasks.loading}
              disabled={tasks.loading}
              onClick={handleRefresh}
            />
          </div>
        </div>
        <div className="grid grid-cols-[minmax(0,1fr)_auto] gap-2 sm:gap-2.5 sm:grid-cols-2 lg:grid-cols-[minmax(0,1fr)_180px_180px_144px]">
          <FilterSearch
            label="搜索任务 ID、节点或操作"
            hideLabel
            placeholder="搜索任务 ID、节点或操作…"
            compactPlaceholder="ID、节点或操作"
            value={searchInput}
            onValueChange={setSearchInput}
          />
          <MobileFilters
            title="筛选任务"
            count={[urlNode, urlOp, urlWindow !== 'all'].filter(Boolean).length}
            onReset={() => write(1, pageSize, { node: null, op: null, window: null })}
          >
            {(inDrawer) => (
              <>
                <Select
                  label="按节点筛选"
                  hideLabel={!inDrawer}
                  disabled={nodes === null}
                  value={urlNode || 'all'}
                  options={nodeOptions}
                  onValueChange={(value) => updateQueryParam('node', value)}
                />
                <Select
                  label="按操作筛选"
                  hideLabel={!inDrawer}
                  value={urlOp || 'all'}
                  options={operationOptions}
                  onValueChange={(value) => updateQueryParam('op', value)}
                />
                <Select
                  label="按时间窗口筛选"
                  hideLabel={!inDrawer}
                  value={urlWindow}
                  options={windowOptions}
                  onValueChange={handleWindowChange}
                />
              </>
            )}
          </MobileFilters>
        </div>
        {!!tasks.page && tasks.stale && (
          <p role="status" className="text-(length:--text-xs) text-text-secondary">
            尚未同步最新状态
          </p>
        )}
      </div>
      <TaskTable
        items={tasks.page?.items ?? []}
        loading={tasks.loading}
        loaded={!!tasks.page}
        state={urlState}
        hasFilter={hasAnyFilter}
        onClearFilter={clearAllFilters}
        onOpen={(id, element) => {
          trigger.current = element;
          setSelected(id);
        }}
      />
      <div className="flex flex-wrap items-center justify-end gap-3">
        {hasAnyFilter && (
          <Button variant="secondary" disabled={tasks.loading} onClick={clearAllFilters}>
            <Eye size={16} aria-hidden="true" />
            查看全部任务
          </Button>
        )}
        {!!tasks.page && (
          <Pagination
            label="任务分页"
            page={pageIndex}
            total={tasks.page.total}
            pageSize={pageSize}
            onPageSizeChange={(size) => write(1, size)}
            onPageChange={(index) => write(index)}
            busy={tasks.loading || tasks.pageFailed}
          />
        )}
      </div>
      <Drawer
        open={open}
        onOpenChange={(v) => {
          if (!v) setSelected('');
        }}
      >
        <DrawerContent
          title="任务详情"
          description="查看真实派发状态与 Agent 回报。"
          onCloseAutoFocus={(event) => {
            event.preventDefault();
            trigger.current?.focus();
          }}
        >
          {selected && (
            <TaskDetails
              key={selected}
              id={selected}
              session={session}
              onCreated={(id) => {
                setSelected(id);
                tasks.refresh();
              }}
            />
          )}
        </DrawerContent>
      </Drawer>
    </>
  );
}
