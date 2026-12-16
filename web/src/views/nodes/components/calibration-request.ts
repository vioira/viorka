import type { TaskRecord } from '@/api/tasks';
import { taskFinished } from '@/views/tasks/task-display';

export type CalibrationRequest = { signature: string; key: string; task?: TaskRecord };

export function calibrationRequest(
  previous: CalibrationRequest | undefined,
  node: string,
  period: string,
  rx: string,
  tx: string,
): CalibrationRequest {
  const signature = JSON.stringify([node, period, rx, tx]);
  if (previous?.signature === signature && (!previous.task || !taskFinished(previous.task)))
    return previous;
  return { signature, key: crypto.randomUUID() };
}

export function acceptsCalibrationUpdate(
  request: CalibrationRequest | undefined,
  next: TaskRecord,
) {
  if (!request || request.key !== next.idempotency_key || next.operation !== 'traffic.calibrate')
    return false;
  const previous = request.task;
  if (!previous) return true;
  if (previous.id !== next.id || previous.node_id !== next.node_id || taskFinished(previous))
    return false;
  if (next.attempt !== previous.attempt) return next.attempt > previous.attempt;
  if (taskFinished(next)) return true;
  const progress = ['queued', 'dispatched', 'accepted', 'running'];
  return (
    Date.parse(next.updated_at) >= Date.parse(previous.updated_at) &&
    progress.indexOf(next.state) >= progress.indexOf(previous.state)
  );
}
