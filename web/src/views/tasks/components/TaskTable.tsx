import { Eye } from 'lucide-react';
import { Link } from 'react-router';
import type { TaskRecord } from '@/api/tasks';
import { Button } from '@/components/arc/button/button';
import DataTable, { type DataColumn } from '@/components/data-table';
import { taskDuration, taskNote } from '../task-display';
import TaskStatus from './TaskStatus';
import TaskTime from './TaskTime';

export default function TaskTable({
  items,
  loading,
  loaded,
  state,
  onOpen,
  onClearFilter,
}: {
  items: TaskRecord[];
  loading: boolean;
  loaded: boolean;
  state: string;
  onClearFilter: () => void;
  onOpen: (id: string, trigger: HTMLButtonElement) => void;
}) {
  const columns: DataColumn<TaskRecord>[] = [
    {
      key: 'id',
      width: 190,
      label: '任务 ID',
      sortable: false,
      render: (_, task) => (
        <Button
          variant="ghost"
          aria-label={`查看任务 ${task.id}`}
          onClick={(event) => {
            onOpen(task.id, event.currentTarget);
          }}
        >
          <span className="max-w-28 truncate font-mono" title={task.id}>
            {task.id}
          </span>
        </Button>
      ),
    },
    {
      key: 'operation_name',
      width: 136,
      label: '类型',
      render: (_, task) => <span className="font-medium">{task.operation_name}</span>,
    },
    {
      key: 'node_name',
      width: 176,
      label: '节点',
      render: (_, task) => (
        <Link
          to={`/nodes/${encodeURIComponent(task.node_id)}`}
          className="inline-flex max-w-40 items-center font-medium text-accent hover:underline focus-visible:underline"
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
      render: (_, task) => (
        <TaskStatus
          state={task.state}
          errorCode={task.error_code}
          diagnostic={task.diagnostic}
          updateDiagnostic={task.update_diagnostic}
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
      render: (_, task) => (
        <span className="block max-w-64 text-text-secondary">{taskNote(task)}</span>
      ),
    },
  ];
  return (
    <section aria-label="任务列表" className="v-card">
      <DataTable
        loaded={loaded}
        loading={loading}
        emptyState={{
          variant: state === 'all' ? 'empty' : 'no-results',
          action:
            state !== 'all' ? (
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
        emptyMessage={state === 'all' ? '暂无任务' : '没有匹配的任务'}
        unknownMessage="任务尚未读取"
      />
    </section>
  );
}
