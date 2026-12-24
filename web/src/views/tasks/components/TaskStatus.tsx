import { taskStates } from '@/api/node-tasks';
import {
  type EngineDiagnostic,
  relayProbeIssue,
  type TaskRelayProbe,
  type UpdateDiagnostic,
} from '@/api/task-diagnostics';
import { Tooltip } from '@/components/arc/tooltip/tooltip';
import { taskNote } from '../task-display';

export default function TaskStatus({
  state,
  errorCode,
  blockedReason,
  diagnostic,
  updateDiagnostic,
  relayProbe,
}: {
  state: string;
  errorCode: string;
  blockedReason?: string;
  diagnostic?: EngineDiagnostic;
  updateDiagnostic?: UpdateDiagnostic;
  relayProbe?: TaskRelayProbe;
}) {
  const issue = relayProbeIssue(state, relayProbe);
  const tone = issue
    ? 'text-(--status-negative-text)'
    : state === 'succeeded'
      ? 'text-(--status-positive-text)'
      : state === 'failed'
        ? 'text-(--status-negative-text) cursor-help'
        : ['dispatched', 'accepted', 'running'].includes(state)
          ? 'text-foreground'
          : 'text-text-secondary';
  const updateErrors: Record<string, string> = {
    engine_result_unknown: '结果未知',
    update_rolled_back: '已回滚',
    update_rollback_failed: '回滚失败',
    update_result_unknown: '结果未知',
  };
  const blocked =
    state === 'queued' && blockedReason
      ? (
          {
            waiting_certificate_staging: '等待证书暂存',
            engine_profile_mismatch: '单引擎模式不匹配',
            engine_unavailable: '等待引擎管理能力',
          } as Record<string, string>
        )[blockedReason]
      : undefined;
  const status = (
    <span className={`inline-flex items-center gap-2 whitespace-nowrap ${tone}`}>
      <span aria-hidden="true" className="size-1.5 shrink-0 rounded-full bg-current" />
      {issue ??
        blocked ??
        (state === 'failed' && errorCode ? updateErrors[errorCode] : undefined) ??
        taskStates[state] ??
        '未知状态'}
    </span>
  );
  if (state !== 'failed' && !blocked) return status;
  return (
    <Tooltip
      content={taskNote({
        state,
        error_code: errorCode,
        blocked_reason: blockedReason,
        diagnostic,
        update_diagnostic: updateDiagnostic,
      })}
    >
      {status}
    </Tooltip>
  );
}
