import { Eye, RefreshCw, X } from 'lucide-react';
import { useEffect, useMemo, useRef, useState } from 'react';
import { useOutletContext, useSearchParams } from 'react-router';
import type { Session } from '@/api/auth';
import { listAllNodes, type NodeListItem } from '@/api/nodes';
import { type TaskQueryFilters, taskFilters, taskOperations } from '@/api/tasks';
import { Button } from '@/components/arc/button/button';
import { Drawer, DrawerContent } from '@/components/arc/drawer/drawer';
import { SearchField } from '@/components/arc/search-field/search-field';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import { Select } from '@/components/arc/select/select';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import HistoryCleanupSettings from '@/components/history-cleanup-settings';
import Pagination from '@/components/pagination';
import { cursorForPage, firstCursor, hasUnknownPage } from '@/hooks/cursor-page';
import { patchQuery, useDebouncedSearchParam, useQueryChoice } from '@/hooks/use-query-choice';
import { useUrlCursor } from '@/hooks/use-url-cursor';
import TaskDetails from './components/TaskDetails';
import TaskMetrics from './components/TaskMetrics';
import TaskTable from './components/TaskTable';
import { useTasks } from './use-tasks';

const PAGE_SIZES = [50] as const;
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
  const [params, setParams] = useSearchParams();
  const rawState = params.get('state') ?? 'all';
  const urlState = VALID_STATES.has(rawState) ? rawState : 'all';
  const { cursor, write } = useUrlCursor(50, PAGE_SIZES);
  const urlNode = params.get('node') ?? '';
  const rawOp = params.get('op') ?? '';
  const urlOp = VALID_OPERATIONS.has(rawOp) ? rawOp : '';
  const [urlWindow, setUrlWindow] = useQueryChoice<TaskWindow>('window', 'all', TASK_WINDOWS, [
    'after',
  ]);
  const [searchInput, setSearchInput, urlQ] = useDebouncedSearchParam('q', 200, ['after']);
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

  const tasks = useTasks(urlState, cursor.after, filters);

  function updateQueryParam(key: 'node' | 'op', value: string) {
    write(firstCursor, 50, { [key]: value === 'all' ? null : value });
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
    setSearchInput('');
    setParams(
      (current) =>
        patchQuery(current, {
          state: null,
          after: null,
          node: null,
          op: null,
          window: null,
          q: null,
        }),
      { replace: true, preventScrollReset: true },
    );
  }
  const selected = params.get('task') ?? '';
  const open = !!selected;
  function setSelected(id: string) {
    write(cursor, 50, { task: id || null });
  }

  const trigger = useRef<HTMLElement | null>(null);

  return (
    <>
      <TaskMetrics summary={tasks.summary} />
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
                write(firstCursor, 50, { state: value === 'all' ? null : value })
              }
            />
          </fieldset>
          <div className="ml-auto flex flex-wrap items-center justify-end gap-2">
            {session.user.role === 'admin' && (
              <HistoryCleanupSettings scope="tasks" session={session} />
            )}
            {!!cursor.after && tasks.pageFailed && (
              <Button variant="secondary" onClick={() => write(firstCursor, 50)}>
                返回第一页
              </Button>
            )}
            {hasAnyFilter && (
              <Button variant="secondary" disabled={tasks.loading} onClick={clearAllFilters}>
                <X size={16} aria-hidden="true" />
                清除筛选
              </Button>
            )}
            <Button
              loading={tasks.loading}
              variant="secondary"
              disabled={tasks.loading}
              onClick={handleRefresh}
            >
              <RefreshCw size={16} aria-hidden="true" />
              刷新任务
            </Button>
          </div>
        </div>
        <div className="grid gap-2.5 sm:grid-cols-2 lg:grid-cols-[minmax(0,1fr)_180px_180px_144px]">
          <SearchField
            label="搜索任务 ID、节点或操作"
            hideLabel
            placeholder="搜索任务 ID、节点或操作…"
            value={searchInput}
            onValueChange={setSearchInput}
          />
          <Select
            label="按节点筛选"
            hideLabel
            disabled={nodes === null}
            value={urlNode || 'all'}
            options={nodeOptions}
            onValueChange={(value) => updateQueryParam('node', value)}
          />
          <Select
            label="按操作筛选"
            hideLabel
            value={urlOp || 'all'}
            options={operationOptions}
            onValueChange={(value) => updateQueryParam('op', value)}
          />
          <Select
            label="按时间窗口筛选"
            hideLabel
            value={urlWindow}
            options={windowOptions}
            onValueChange={handleWindowChange}
          />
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
            page={cursor.history.length + 1}
            onFirstPage={hasUnknownPage(cursor) ? () => write(firstCursor) : undefined}
            hasNext={!!tasks.page.next_cursor}
            busy={tasks.loading || tasks.pageFailed}
            onPageChange={(page) => {
              const next = cursorForPage(cursor, page, tasks.page?.next_cursor ?? '');
              if (next !== cursor) write(next);
            }}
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
