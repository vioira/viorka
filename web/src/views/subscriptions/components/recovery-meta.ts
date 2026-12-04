import type { RecoveryService, RecoveryStatus } from '@/api/subscriptions';
import type { BadgeTone } from '@/components/arc/badge/badge';
import { isRecoveryPending } from '../context';

export const RECOVERY_ACTIVE_TASK_STATES = new Set(['queued', 'dispatched', 'accepted', 'running']);

export type RecoveryLens = 'all' | 'needs_check' | 'needs_confirm' | 'completed';

export interface RecoveryStage {
  label: string;
  tone: BadgeTone;
}

export interface RecoverySummary {
  total: number;
  needsCheck: number;
  needsConfirm: number;
  completed: number;
}

export interface RecoveryStepSummary {
  key: 'config' | 'orphans' | 'endpoints';
  index: number;
  title: string;
  statusLabel: string;
  tone: BadgeTone;
  done: boolean;
  active: boolean;
}

export const RECOVERY_CHANGE_LABELS: Record<
  RecoveryService['change'],
  { label: string; tone: BadgeTone }
> = {
  added: { label: '节点新增', tone: 'info' },
  changed: { label: '配置变化', tone: 'warning' },
  removed: { label: '节点已移除', tone: 'neutral' },
  unchanged: { label: '与面板一致', tone: 'neutral' },
};

export function isRecoveryTaskRunning(item: RecoveryStatus): boolean {
  return RECOVERY_ACTIVE_TASK_STATES.has(item.task_state);
}

export function isServiceConfirmable(service: RecoveryService): boolean {
  return service.enabled && service.change !== 'removed';
}

export function countUnconfirmedServices(item: RecoveryStatus): number {
  return item.services.filter((service) => isServiceConfirmable(service) && !service.confirmed)
    .length;
}

export function countConfirmableServices(item: RecoveryStatus): number {
  return item.services.filter(isServiceConfirmable).length;
}

export function recoveryStage(item: RecoveryStatus): RecoveryStage {
  if (isRecoveryTaskRunning(item)) return { label: '核对中', tone: 'info' };
  if (item.state === 'mismatch') return { label: '配置不一致', tone: 'warning' };
  if (item.state === 'matched') {
    if (item.orphan_scan_state === 'scanning') return { label: '核对授权中', tone: 'info' };
    if (item.orphan_count) return { label: `${item.orphan_count} 个独有授权`, tone: 'warning' };
    if (item.runtime_status === 'not_installed') return { label: '节点未安装', tone: 'neutral' };
    const unconfirmed = countUnconfirmedServices(item);
    if (unconfirmed > 0) return { label: `${unconfirmed} 入口待确认`, tone: 'warning' };
    return { label: '已完成', tone: 'success' };
  }
  if (item.task_state === 'failed' || item.task_state === 'cancelled') {
    return { label: '核对失败', tone: 'danger' };
  }
  return { label: '待核对', tone: 'neutral' };
}

export function recoveryQueueHint(item: RecoveryStatus): string {
  if (isRecoveryTaskRunning(item)) return '正在执行只读核对任务';
  if (item.state === 'mismatch') {
    return item.changes.length > 0
      ? `发现 ${item.changes.length} 项配置差异`
      : '配置与面板记录存在差异';
  }
  if (item.state === 'matched') {
    if (item.orphan_scan_state === 'scanning') return '正在核对节点共享授权清单';
    if (item.orphan_count) return `${item.orphan_count} 个节点独有授权待处理`;
    if (item.runtime_status === 'not_installed') return '节点未安装该引擎，旧服务已失效';
    const total = countConfirmableServices(item);
    const unconfirmed = countUnconfirmedServices(item);
    if (unconfirmed > 0) return `${total - unconfirmed} / ${total} 个公网入口已确认`;
    if (total > 0) return `全部 ${total} 个公网入口已确认`;
    return '配置已核对一致';
  }
  if (item.task_state === 'failed' || item.task_state === 'cancelled') {
    return '最近核对失败，可重新发起';
  }
  if (item.node_state !== 'online') return '节点离线，上线后可核对';
  return '等待发起只读核对';
}

export function classifyRecoveryLens(item: RecoveryStatus): Exclude<RecoveryLens, 'all'> {
  if (!isRecoveryPending(item)) return 'completed';
  if (item.state !== 'matched') return 'needs_check';
  return 'needs_confirm';
}

export function summarizeRecoveries(items: RecoveryStatus[]): RecoverySummary {
  let needsCheck = 0;
  let needsConfirm = 0;
  let completed = 0;
  for (const item of items) {
    const bucket = classifyRecoveryLens(item);
    if (bucket === 'needs_check') needsCheck++;
    else if (bucket === 'needs_confirm') needsConfirm++;
    else completed++;
  }
  return { total: items.length, needsCheck, needsConfirm, completed };
}

export function filterRecoveries(
  items: RecoveryStatus[],
  lens: RecoveryLens,
  query: string,
): RecoveryStatus[] {
  const keyword = query.trim().toLowerCase();
  return items.filter((item) => {
    if (lens !== 'all' && classifyRecoveryLens(item) !== lens) return false;
    if (!keyword) return true;
    return `${item.node_name} ${item.engine_name}`.toLowerCase().includes(keyword);
  });
}

export function findNextPendingEngine(
  items: RecoveryStatus[],
  currentEngineId: string,
): RecoveryStatus | null {
  if (items.length === 0) return null;
  const currentIndex = items.findIndex((item) => item.engine_id === currentEngineId);
  const start = currentIndex >= 0 ? currentIndex + 1 : 0;
  for (let offset = 0; offset < items.length; offset++) {
    const candidate = items[(start + offset) % items.length];
    if (candidate.engine_id !== currentEngineId && isRecoveryPending(candidate)) {
      return candidate;
    }
  }
  return null;
}

export function sortRecoveryServices(services: RecoveryService[]): RecoveryService[] {
  const rank = (service: RecoveryService): number => {
    if (isServiceConfirmable(service) && !service.confirmed) return 0;
    if (isServiceConfirmable(service) && service.confirmed) return 1;
    return 2;
  };
  return [...services].sort((a, b) => rank(a) - rank(b));
}

export function buildRecoverySteps(item: RecoveryStatus): RecoveryStepSummary[] {
  const steps: RecoveryStepSummary[] = [];
  const running = isRecoveryTaskRunning(item);
  const configDone = item.state === 'matched';

  steps.push({
    key: 'config',
    index: 1,
    title: '核对节点配置',
    statusLabel: running
      ? '核对中'
      : item.state === 'matched'
        ? item.runtime_status === 'not_installed'
          ? '未安装'
          : '已一致'
        : item.state === 'mismatch'
          ? `${item.changes.length || 1} 项差异`
          : item.task_state === 'failed' || item.task_state === 'cancelled'
            ? '核对失败'
            : '待核对',
    tone: running
      ? 'info'
      : item.state === 'matched'
        ? 'success'
        : item.state === 'mismatch'
          ? 'warning'
          : item.task_state === 'failed' || item.task_state === 'cancelled'
            ? 'danger'
            : 'neutral',
    done: configDone,
    active: !configDone,
  });

  if (item.orphan_scan_state) {
    const scanning = item.orphan_scan_state === 'scanning';
    const orphanCount = item.orphan_count ?? 0;
    const orphanDone = configDone && !scanning && orphanCount === 0;
    steps.push({
      key: 'orphans',
      index: 2,
      title: '清理独有授权',
      statusLabel: scanning ? '核对中' : orphanCount > 0 ? `${orphanCount} 个待处理` : '已核对',
      tone: scanning ? 'info' : orphanCount > 0 ? 'warning' : 'success',
      done: orphanDone,
      active: configDone && !orphanDone,
    });
  }

  const confirmable = countConfirmableServices(item);
  const unconfirmed = countUnconfirmedServices(item);
  const endpointsDone = configDone && unconfirmed === 0;
  const endpointIndex = steps.length + 1;

  steps.push({
    key: 'endpoints',
    index: endpointIndex,
    title: '确认公网入口',
    statusLabel: !configDone
      ? '等待配置核对'
      : confirmable === 0
        ? '无需确认'
        : unconfirmed > 0
          ? `${unconfirmed} / ${confirmable} 待确认`
          : `全部 ${confirmable} 项已确认`,
    tone: !configDone ? 'neutral' : unconfirmed > 0 ? 'warning' : 'success',
    done: endpointsDone,
    active: configDone && !endpointsDone,
  });

  return steps;
}
