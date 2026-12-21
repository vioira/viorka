import { Eye, FunnelX } from 'lucide-react';
import { useEffect, useMemo, useRef } from 'react';
import { useOutletContext, useSearchParams } from 'react-router';
import type { Session } from '@/api/auth';
import { type TaskQueryFilters, taskFilters, taskOperations } from '@/api/tasks';
import { Button } from '@/components/arc/button/button';
import { Drawer, DrawerContent } from '@/components/arc/drawer/drawer';
import { Select } from '@/components/arc/select/select';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { Tooltip } from '@/components/arc/tooltip/tooltip';
import HistoryCleanupSettings from '@/components/history-cleanup-settings';
import { FilterSearch, MobileFilters } from '@/components/mobile-filters';
import Pagination from '@/components/pagination';
import { RefreshButton } from '@/components/refresh-button';
import { useDebouncedSearchParam, useQueryChoice } from '@/hooks/use-query-choice';
import { useUrlPage } from '@/hooks/use-url-page';
import TaskDetails from './components/TaskDetails';
import TaskMetrics from './components/TaskMetrics';
import TaskNodeFilter from './components/TaskNodeFilter';
import TaskTable from './components/TaskTable';
import { isTaskID, TASK_WINDOWS, type TaskWindow, useTasks } from './use-tasks';

const VALID_STATES = new Set(taskFilters.map((f) => f.value));
const VALID_OPERATIONS = new Set<string>(taskOperations.map((item) => item.value));
const CLEARED_FILTERS = { state: null, node: null, op: null, window: null };
const filterSelectClass =
  'border-text-muted/85! bg-(--input-background)! hover:bg-surface-muted! data-[state=open]:bg-surface-muted!';

const WINDOW_LABELS: Record<TaskWindow, string> = {
  all: '全部时间',
  '1h': '近 1 小时',
  '24h': '近 24 小时',
  '7d': '近 7 天',
  '30d': '近 30 天',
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
  const { toast, dismiss } = useToastStack();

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

  const filters: TaskQueryFilters = { node_id: urlNode, operation: urlOp, q: urlQ.trim() };

  const filterCount = [urlState !== 'all', urlNode, urlOp, urlWindow !== 'all'].filter(
    Boolean,
  ).length;
  const hasAnyFilter = filterCount > 0 || Boolean(urlQ.trim() || searchInput.trim());

  const tasks = useTasks(urlState, pageIndex, pageSize, filters, urlWindow);
  const canReturnToFirstPage = pageIndex > 1 && tasks.pageFailed;

  function handleWindowChange(next: string) {
    const chosen = TASK_WINDOWS.find((item) => item === next) ?? 'all';
    setUrlWindow(chosen);
  }

  function clearFilters() {
    write(1, pageSize, CLEARED_FILTERS);
  }

  function showAllTasks() {
    discardSearchDraft();
    write(1, pageSize, { ...CLEARED_FILTERS, q: null });
  }

  const selected = params.get('task') ?? '';
  const open = isTaskID(selected);
  const search = useRef<HTMLInputElement>(null);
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
        <div
          role="group"
          aria-label="任务搜索与筛选"
          className="grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-center gap-2 xl:grid-cols-[minmax(0,1fr)_max(40rem,50%)_auto]"
        >
          <div className="grid min-w-0 grid-flow-col grid-cols-[minmax(0,1fr)] gap-2 max-sm:col-span-full [&_:has(>input)]:border-text-muted/85! [&_:has(>input:focus)]:border-(--accent-strong)!">
            <FilterSearch
              ref={search}
              label="搜索任务 ID、节点或操作"
              hideLabel
              placeholder="搜索任务 ID、节点或操作…"
              compactPlaceholder="任务 ID、节点或操作"
              className="placeholder:text-text-secondary!"
              autoComplete="off"
              spellCheck={false}
              value={searchInput}
              onValueChange={setSearchInput}
            />
            {filterCount > 0 && (
              <Tooltip content="清除筛选">
                <Button
                  type="button"
                  variant="secondary"
                  className="size-(--control-height-md) border-text-muted/85! px-0! max-sm:hidden!"
                  aria-label="清除筛选"
                  onClick={(event) => {
                    clearFilters();
                    if (event.detail === 0) search.current?.focus();
                  }}
                >
                  <FunnelX size={16} strokeWidth={1.75} aria-hidden="true" />
                </Button>
              </Tooltip>
            )}
          </div>
          <div className="min-w-0 text-foreground sm:grid sm:grid-cols-[1fr_1.25fr_minmax(12rem,1.5fr)_minmax(8rem,1fr)] sm:gap-2 sm:max-xl:col-span-full sm:max-xl:row-start-2 [&>button]:border-text-muted/85!">
            <MobileFilters title="筛选任务" count={filterCount} onReset={clearFilters}>
              {(inDrawer) => (
                <>
                  <Select
                    label="筛选任务状态"
                    className={filterSelectClass}
                    hideLabel={!inDrawer}
                    options={taskFilters}
                    value={urlState}
                    onValueChange={(value) =>
                      write(1, pageSize, { state: value === 'all' ? null : value })
                    }
                  />
                  <TaskNodeFilter
                    hideLabel={!inDrawer}
                    value={urlNode}
                    name={tasks.page?.items.find((task) => task.node_id === urlNode)?.node_name}
                    onValueChange={(value) => write(1, pageSize, { node: value || null })}
                  />
                  <Select
                    label="按操作筛选"
                    className={filterSelectClass}
                    hideLabel={!inDrawer}
                    value={urlOp || 'all'}
                    options={operationOptions}
                    onValueChange={(value) =>
                      write(1, pageSize, { op: value === 'all' ? null : value })
                    }
                  />
                  <Select
                    label="按时间窗口筛选"
                    className={filterSelectClass}
                    hideLabel={!inDrawer}
                    value={urlWindow}
                    options={windowOptions}
                    onValueChange={handleWindowChange}
                  />
                </>
              )}
            </MobileFilters>
          </div>
          <div className="flex items-center justify-end gap-2 xl:ml-2 [&>button]:border-text-muted/85!">
            {session.user.role === 'admin' && (
              <HistoryCleanupSettings scope="tasks" session={session} />
            )}
            <RefreshButton label="刷新任务" loading={tasks.loading} onClick={tasks.refresh} />
          </div>
        </div>
        {((!!tasks.page && tasks.stale) || canReturnToFirstPage) && (
          <div className="flex flex-wrap items-center gap-2">
            {!!tasks.page && (
              <p role="status" className="text-(length:--text-xs) text-text-secondary">
                尚未同步最新状态
              </p>
            )}
            {canReturnToFirstPage && (
              <Button variant="secondary" onClick={() => write(1, pageSize)}>
                返回第一页
              </Button>
            )}
          </div>
        )}
      </div>
      <TaskTable
        items={tasks.page?.items ?? []}
        loading={tasks.loading}
        loaded={!!tasks.page}
        state={urlState}
        hasFilter={hasAnyFilter}
        onClearFilter={showAllTasks}
        onOpen={(id, element) => {
          trigger.current = element;
          setSelected(id);
        }}
      />
      {tasks.page && (
        <div className="flex flex-wrap items-center justify-end gap-3">
          {hasAnyFilter && tasks.page.items.length > 0 && (
            <Button variant="secondary" disabled={tasks.loading} onClick={showAllTasks}>
              <Eye size={16} aria-hidden="true" />
              查看全部任务
            </Button>
          )}
          <Pagination
            label="任务分页"
            page={pageIndex}
            total={tasks.page.total}
            pageSize={pageSize}
            onPageSizeChange={(size) => write(1, size)}
            onPageChange={(index) => write(index)}
            busy={tasks.loading || tasks.pageFailed}
          />
        </div>
      )}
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
