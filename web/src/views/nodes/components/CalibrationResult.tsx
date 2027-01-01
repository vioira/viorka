import type { TaskRecord } from '@/api/tasks';
import { formatBytes } from '@/utils/byte-units';
import { trafficTime } from '@/utils/traffic-settings';
import TaskTime from '@/views/tasks/components/TaskTime';
import { calibrationReceipt, taskNote } from '@/views/tasks/task-display';

export function CalibrationResult({ task, timeZone }: { task: TaskRecord; timeZone?: string }) {
  const result = calibrationReceipt(task);
  if (!result) {
    return (
      <span className="wrap-anywhere text-text-secondary">
        {task.state === 'succeeded' ? '回执待核对' : taskNote(task)}
      </span>
    );
  }
  const { before, after } = result;
  return (
    <div className="min-w-0 space-y-1 wrap-anywhere tabular-nums">
      <p className="text-text-secondary">
        计费周期始于{' '}
        {timeZone ? (
          <time dateTime={before.period_start}>
            {trafficTime(before.period_start, timeZone)}（{timeZone}）
          </time>
        ) : (
          <TaskTime value={before.period_start} />
        )}
      </p>
      {(
        [
          ['上传', 'tx_bytes'],
          ['下载', 'rx_bytes'],
        ] as const
      ).map(([label, field]) => {
        const delta = BigInt(after[field]) - BigInt(before[field]);
        return (
          <p key={field}>
            <span className="text-text-secondary">{label} </span>
            <span title={`${before[field]} B`}>{formatBytes(before[field])}</span>
            {' → '}
            <span title={`${after[field]} B`}>{formatBytes(after[field])}</span>
            <span className="text-text-secondary" title={`${delta} B`}>
              （{delta < 0n ? '−' : delta > 0n ? '+' : ''}
              {formatBytes(delta < 0n ? -delta : delta)}）
            </span>
          </p>
        );
      })}
    </div>
  );
}
