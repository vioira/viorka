import { relayProbeIssue } from '@/api/task-diagnostics';
import type { TaskAttemptEvent, TaskRecord } from '@/api/tasks';
import { taskDuration, taskFinished, taskNote } from '../task-display';
import TaskTime from './TaskTime';

const phaseLabels: Record<TaskAttemptEvent['state'], string> = {
  dispatched: '已派发',
  accepted: 'Agent 已接收',
  running: '开始执行',
};

function terminalLabel(task: TaskRecord) {
  const issue = relayProbeIssue(task.state, task.relay_probe);
  if (issue) return issue;
  if (task.state === 'cancelled') return '已取消';
  if (task.state === 'rolled_back' || task.error_code === 'update_rolled_back') return '已回滚';
  if (
    task.inspect_engine_id ||
    task.error_code === 'update_result_unknown' ||
    task.error_code === 'engine_result_unknown'
  )
    return '结果未知';
  return task.state === 'succeeded' ? '确认成功' : '任务失败';
}

export default function TaskTimeline({ task }: { task: TaskRecord }) {
  const events = task.attempt_events ?? [];
  const steps = [
    { key: 'created', label: '创建任务并入队', at: task.created_at },
    ...events.map((event) => ({
      key: `${event.attempt}-${event.state}`,
      label: `${phaseLabels[event.state]}${task.attempt > 1 ? `（第 ${event.attempt} 次）` : ''}`,
      at: event.recorded_at,
    })),
  ];
  if (taskFinished(task)) {
    steps.push({ key: 'terminal', label: terminalLabel(task), at: task.updated_at });
  }
  const incomplete = events.filter((event) => event.state === 'dispatched').length < task.attempt;
  return (
    <section aria-label="任务执行时间线" className="space-y-4 border-y border-border py-6">
      <h3 className="font-medium">执行时间线</h3>
      <ol className="space-y-3">
        {steps.map((step) => (
          <li
            key={step.key}
            className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1 wrap-anywhere tabular-nums"
          >
            <span>{step.label}</span>
            <span className="text-text-secondary">
              <TaskTime value={step.at} />
            </span>
          </li>
        ))}
      </ol>
      <div className="flex flex-wrap justify-between gap-2 border-t border-border pt-4 tabular-nums">
        <span>总耗时（含排队）</span>
        <span>{taskDuration(task)}</span>
      </div>
      <p className="wrap-anywhere text-text-secondary">
        {taskNote(task)}
        {incomplete && <span className="mt-1 block">部分派发时间未记录。</span>}
      </p>
    </section>
  );
}
