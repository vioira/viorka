import { Eye } from 'lucide-react';
import { Link } from 'react-router';
import type { TaskRecord } from '@/api/tasks';
import { Button } from '@/components/arc/button/button';
import DataTable, { type DataColumn } from '@/components/data-table';
import { taskDuration, taskNote } from '../task-display';
import TaskStatus from './TaskStatus';
import TaskTime from './TaskTime';

type TaskRow = Omit<TaskRecord, 'idempotency_key' | 'result' | 'deadline_at' | 'operation'>;

export default function TaskTable({
  items,
  loading,
  loaded,
  state,
  hasFilter,
  onOpen,
  onClearFilter,
}: {
  items: TaskRow[];
  loading: boolean;
  loaded: boolean;
  state: string;
  hasFilter?: boolean;
  onClearFilter: () => void;
  onOpen: (id: string, trigger: HTMLElement | null) => void;
}) {
  const filtered = hasFilter ?? state !== 'all';
  const columns: DataColumn<TaskRow>[] = [
    {
      key: 'id',
      width: 190,
      label: '任务 ID',
      sortable: false,
      mobileRole: 'subtitle',
      render: (_, task) => (
        <button
          type="button"
          className="inline-flex max-w-full items-center text-left font-mono text-text-secondary underline-offset-4 hover:text-foreground hover:underline focus-visible:underline"
          aria-label={`查看任务 ${task.id}`}
          onClick={(event) => {
            onOpen(task.id, event.currentTarget);
          }}
        >
          <span className="max-w-full truncate sm:max-w-28" title={task.id}>
            {task.id}
          </span>
        </button>
      ),
    },
    {
      key: 'operation_name',
      width: 136,
      label: '类型',
      mobileRole: 'title',
      render: (_, task) => <span className="font-medium wrap-anywhere">{task.operation_name}</span>,
    },
    {
      key: 'node_name',
      width: 176,
      label: '节点',
      render: (_, task) => (
        <Link
          to={`/nodes/${encodeURIComponent(task.node_id)}`}
          className="inline-flex max-w-full items-center font-medium text-accent hover:underline focus-visible:underline sm:max-w-40"
          title={`${task.node_name} (${task.node_id})`}
          aria-label={`查看节点 ${task.node_name || task.node_id} 详情`}
        >
          <span className="truncate">{task.node_name || task.node_id}</span>
        </Link>
      ),
    },
    {
      key: 'state',
      width: 112,
      label: '状态',
      mobileRole: 'status',
      render: (_, task) => (
        <TaskStatus
          state={task.state}
          errorCode={task.error_code}
          blockedReason={task.blocked_reason}
          diagnostic={task.diagnostic}
          updateDiagnostic={task.update_diagnostic}
          relayProbe={task.relay_probe}
        />
      ),
    },
    {
      key: 'attempt',
      width: 88,
      label: '尝试',
      render: (_, task) => (
        <span className="whitespace-nowrap text-text-secondary tabular-nums">
          {task.attempt} / {task.max_attempts}
        </span>
      ),
    },
    {
      key: 'created_at',
      width: 192,
      label: '创建时间',
      render: (_, task) => (
        <span className="whitespace-nowrap text-text-secondary">
          <TaskTime value={task.created_at} />
        </span>
      ),
    },
    {
      key: 'duration',
      width: 112,
      label: '总耗时',
      sortable: false,
      render: (_, task) => (
        <span className="whitespace-nowrap text-text-secondary tabular-nums">
          {taskDuration(task)}
        </span>
      ),
    },
    {
      key: 'note',
      width: 264,
      label: '说明',
      sortable: false,
      mobileRole: 'wide',
      render: (_, task) => (
        <span
          className={`block wrap-anywhere sm:max-w-64 ${
            task.state === 'failed' ? 'text-danger' : 'text-text-secondary'
          }`}
        >
          {taskNote(task)}
        </span>
      ),
    },
  ];
  return (
    <section
      aria-label="任务列表"
      className="min-w-0 sm:rounded-(--radius-surface) sm:border-[1px] sm:border-border sm:bg-surface sm:p-5"
    >
      <DataTable
        loaded={loaded}
        loading={loading}
        emptyState={{
          variant: filtered ? 'no-results' : 'empty',
          action: filtered ? (
            <Button variant="secondary" disabled={loading} onClick={onClearFilter}>
              <Eye size={16} aria-hidden="true" />
              查看全部任务
            </Button>
          ) : undefined,
        }}
        rows={items}
        columns={columns}
        rowKey="id"
        caption="持久化任务"
        minWidth={1270}
        onRowClick={(task) => {
          onOpen(
            task.id,
            document.activeElement instanceof HTMLElement ? document.activeElement : null,
          );
        }}
        emptyMessage={filtered ? '没有匹配的任务' : '暂无任务'}
        unknownMessage="任务尚未读取"
      />
    </section>
  );
}
