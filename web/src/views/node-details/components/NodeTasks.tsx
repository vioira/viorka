import { RefreshCw } from 'lucide-react';
import { useCallback, useEffect, useRef, useState } from 'react';
import type { Session } from '@/api/auth';
import { getNodeTask, listNodeTasks, type NodeTask } from '@/api/node-tasks';
import { Button } from '@/components/arc/button/button';
import { Drawer, DrawerContent } from '@/components/arc/drawer/drawer';
import DataTable from '@/components/data-table';
import { useRealtimeConnection, useServerEvent } from '@/hooks/realtime';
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
  const [more, setMore] = useState(false);
  const rows = useRef<NodeTask[]>([]);
  const pages = useRef(1);
  const request = useRef<AbortController | null>(null);
  const inFlight = useRef<Promise<void> | null>(null);
  const resync = useRef(false);
  const pending = useRef(new Set<string>());
  const updates = useRef(new Map<string, NodeTask>());
  const connection = useRealtimeConnection();
  const [, report] = useToastFeedback('error');
  const load = useCallback(
    (mode: 'sync' | 'more' | 'changes' = 'sync'): Promise<void> => {
      if (inFlight.current) {
        if (mode === 'sync') resync.current = true;
        return inFlight.current;
      }
      const controller = new AbortController();
      request.current = controller;
      setLoading(true);
      const work = (async () => {
        try {
          let currentMode = mode;
          do {
            resync.current = false;
            if (currentMode === 'sync' || currentMode === 'more') {
              const next = currentMode === 'more' ? [...rows.current] : [];
              let batch: NodeTask[] = [];
              for (let page = 0; page < (currentMode === 'more' ? 1 : pages.current); page++) {
                batch = await listNodeTasks(id, next.at(-1)?.id, controller.signal);
                next.push(...batch);
                if (batch.length < 50) break;
              }
              if (controller.signal.aborted) return;
              rows.current = next;
              if (currentMode === 'more') pages.current++;
              setMore(batch.length === 50);
            }
            const ids = [...pending.current];
            pending.current.clear();
            for (const taskId of ids) {
              const task =
                updates.current.get(taskId) ?? (await getNodeTask(id, taskId, controller.signal));
              updates.current.delete(taskId);
              if (controller.signal.aborted) return;
              const exists = rows.current.some((item) => item.id === task.id);
              const last = rows.current.at(-1);
              if (
                exists ||
                !last ||
                task.created_at > last.created_at ||
                (task.created_at === last.created_at && task.id > last.id)
              ) {
                rows.current = [...rows.current.filter((item) => item.id !== task.id), task].sort(
                  (a, b) => b.created_at.localeCompare(a.created_at) || b.id.localeCompare(a.id),
                );
              }
            }
            if (rows.current.length > pages.current * 50) {
              rows.current = rows.current.slice(0, pages.current * 50);
              setMore(true);
            }
            setItems(rows.current);
            setLoaded(true);
            report('');
            currentMode = resync.current ? 'sync' : 'changes';
          } while (resync.current || pending.current.size > 0);
        } catch (error) {
          if (!controller.signal.aborted)
            report(error instanceof Error ? error.message : '无法读取任务，请刷新重试。');
        } finally {
          if (request.current === controller) {
            setLoading(false);
            inFlight.current = null;
          }
        }
      })();
      inFlight.current = work;
      return work;
    },
    [id, report],
  );
  const { initialized, enabled, generation } = connection;
  useEffect(() => {
    if (!initialized) return;
    if (!enabled || generation > 0) {
      void load();
      return;
    }
    const timer = setTimeout(() => void load(), 3000);
    return () => clearTimeout(timer);
  }, [initialized, enabled, generation, load]);
  useEffect(
    () => () => {
      request.current?.abort();
      inFlight.current = null;
    },
    [],
  );
  useServerEvent(
    (event) => {
      if (
        event.type !== 'change' ||
        event.change.kind !== 'tasks' ||
        (event.change.node_id && event.change.node_id !== id)
      )
        return;
      if (!event.change.task_id || pending.current.size >= 256) {
        pending.current.clear();
        void load();
        return;
      }
      if (event.change.task) updates.current.set(event.change.task_id, event.change.task);
      pending.current.add(event.change.task_id);
      void load('changes');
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
      {more && (
        <Button variant="secondary" disabled={loading} onClick={() => void load('more')}>
          加载更多任务
        </Button>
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
