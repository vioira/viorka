import { RefreshCw } from 'lucide-react';
import { useCallback, useEffect, useRef, useState } from 'react';
import type { Session } from '@/api/auth';
import { listNodeTasks, type NodeTask } from '@/api/node-tasks';
import { Button } from '@/components/arc/button/button';
import { Drawer, DrawerContent } from '@/components/arc/drawer/drawer';
import DataTable from '@/components/data-table';
import Pagination from '@/components/pagination';
import { useRealtimeConnection, useServerEvent } from '@/hooks/realtime';
import { useLocalPage } from '@/hooks/use-local-page';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import TaskDetails from '@/views/tasks/components/TaskDetails';
import TaskStatus from '@/views/tasks/components/TaskStatus';
import TaskTime from '@/views/tasks/components/TaskTime';
import { taskNote } from '@/views/tasks/task-display';

export default function NodeTasks({ id, session }: { id: string; session: Session }) {
  const [selected, setSelected] = useState('');
  const trigger = useRef<HTMLButtonElement | null>(null);
  const [items, setItems] = useState<NodeTask[]>([]);
  const [loaded, setLoaded] = useState(false);
  const [loading, setLoading] = useState(true);
  const paging = useLocalPage(50);
  const { page, pageSize } = paging;
  const [total, setTotal] = useState(0);
  const request = useRef<AbortController | null>(null);
  const connection = useRealtimeConnection();
  const [, report] = useToastFeedback('error');
  const queued = useRef(false);
  const load = useCallback(async () => {
    if (request.current) {
      queued.current = true;
      return;
    }
    const controller = new AbortController();
    request.current = controller;
    setLoading(true);
    try {
      do {
        queued.current = false;
        const result = await listNodeTasks(id, page, controller.signal, pageSize);
        if (controller.signal.aborted) return;
        setItems(result.items);
        setTotal(result.total);
        setLoaded(true);
        report('');
      } while (queued.current);
    } catch (error) {
      if (!controller.signal.aborted)
        report(error instanceof Error ? error.message : '无法读取任务，请刷新重试。');
    } finally {
      if (request.current === controller) {
        request.current = null;
        setLoading(false);
      }
    }
  }, [id, page, pageSize, report]);
  const { initialized, enabled, generation } = connection;
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    if (initialized) {
      if (!enabled || generation > 0) void load();
      else timer = setTimeout(() => void load(), 3000);
    }
    return () => {
      clearTimeout(timer);
      request.current?.abort();
      request.current = null;
      queued.current = false;
    };
  }, [initialized, enabled, generation, load]);
  useServerEvent(
    (event) => {
      if (
        event.type !== 'change' ||
        event.change.kind !== 'tasks' ||
        (event.change.node_id && event.change.node_id !== id)
      )
        return;
      void load();
    },
    [{ kind: 'tasks', node_id: id }],
  );
  return (
    <section aria-label="节点任务" className="min-w-0 space-y-6">
      <div className="flex justify-end">
        <Button
          loading={loading}
          variant="secondary"
          disabled={loading}
          onClick={() => void load()}
        >
          <RefreshCw size={16} aria-hidden="true" />
          刷新任务
        </Button>
      </div>
      <div className="min-w-0 sm:rounded-(--radius-surface) sm:border-[1px] sm:border-border sm:bg-surface sm:p-5">
        <DataTable
          loading={loading}
          loaded={loaded}
          rows={items}
          rowKey="id"
          caption="该节点的持久化任务"
          minWidth={720}
          emptyMessage="该节点暂无任务"
          unknownMessage="任务尚未读取"
          columns={[
            {
              key: 'id',
              label: '任务 ID',
              width: 190,
              sortable: false,
              mobileRole: 'subtitle',
              render: (_, task) => (
                <button
                  type="button"
                  className="block max-w-full truncate font-mono text-accent hover:underline sm:max-w-28"
                  title={task.id}
                  aria-label={`查看任务 ${task.id}`}
                  onClick={(e) => {
                    trigger.current = e.currentTarget;
                    setSelected(task.id);
                  }}
                >
                  {task.id}
                </button>
              ),
            },
            {
              key: 'operation_name',
              label: '类型',
              width: 176,
              mobileRole: 'title',
              render: (_, task) => (
                <span className="font-medium wrap-anywhere">{task.operation_name}</span>
              ),
            },
            {
              key: 'state',
              label: '状态',
              width: 112,
              mobileRole: 'status',
              render: (_, task) => (
                <TaskStatus
                  state={task.state}
                  errorCode={task.error_code}
                  blockedReason={task.blocked_reason}
                  diagnostic={task.diagnostic}
                  updateDiagnostic={task.update_diagnostic}
                />
              ),
            },
            {
              key: 'attempt',
              label: '执行次数',
              width: 88,
              render: (_, task) => (
                <span className="whitespace-nowrap text-text-secondary tabular-nums">
                  {task.attempt}
                </span>
              ),
            },
            {
              key: 'error_code',
              label: '说明',
              width: 190,
              render: (_, task) => <span className="text-text-secondary">{taskNote(task)}</span>,
            },
            {
              key: 'created_at',
              label: '创建时间',
              width: 192,
              render: (_, task) => (
                <span className="whitespace-nowrap text-text-secondary">
                  <TaskTime value={task.created_at} />
                </span>
              ),
            },
          ]}
        />
      </div>
      {loaded && (
        <Pagination
          label="节点任务分页"
          {...paging}
          total={total}
          busy={loading}
          maxPageSize={100}
        />
      )}
      <Drawer
        open={!!selected}
        onOpenChange={(open) => {
          if (!open) setSelected('');
        }}
      >
        <DrawerContent
          title="任务详情"
          onCloseAutoFocus={(e) => {
            e.preventDefault();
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
                void load();
              }}
            />
          )}
        </DrawerContent>
      </Drawer>
    </section>
  );
}
