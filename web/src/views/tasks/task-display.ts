import { engineNames, engineStatus, engineSyncError } from '@/api/engines';
import { engineStages, updateFailureNote } from '@/api/task-diagnostics';
import type { TaskRecord } from '@/api/tasks';
import { decimalCounter } from '@/api/telemetry';
import { probeStageLabel } from '@/components/proxy/relay-meta';

function calibrationValues(value: unknown) {
  if (!value || typeof value !== 'object') return;
  const { period_start, rx_bytes, tx_bytes } = value as Record<string, unknown>;
  if (
    typeof period_start === 'string' &&
    Number.isFinite(Date.parse(period_start)) &&
    decimalCounter(rx_bytes) &&
    decimalCounter(tx_bytes)
  )
    return { period_start, rx_bytes, tx_bytes };
}

export function calibrationReceipt(task: TaskRecord) {
  if (
    task.operation !== 'traffic.calibrate' ||
    task.state !== 'succeeded' ||
    !task.result ||
    typeof task.result !== 'object'
  )
    return;
  const result = task.result as Record<string, unknown>;
  if (
    result.task_id !== task.id ||
    result.resource_id !== task.node_id ||
    result.attempt !== task.attempt ||
    task.attempt < 1 ||
    result.state !== 'succeeded'
  )
    return;
  const before = calibrationValues(result.traffic_before);
  const after = calibrationValues(result.traffic_calibration);
  if (before && after && Date.parse(before.period_start) === Date.parse(after.period_start)) {
    return { before, after };
  }
}

export function inspectedEngineStatus(task: TaskRecord) {
  if (task.operation !== 'engine.inspect' || task.state !== 'succeeded' || task.attempt < 1) return;
  const result = task.result as Record<string, unknown> | null;
  if (
    result?.task_id !== task.id ||
    result.attempt !== task.attempt ||
    result.state !== 'succeeded'
  )
    return;
  const engine = result.engine as Record<string, unknown> | undefined;
  const name = engineNames.find((value) => value === engine?.name);
  if (
    !name ||
    typeof engine?.status !== 'string' ||
    !['installed', 'running', 'stopped', 'not_installed', 'degraded', 'unknown'].includes(
      engine.status,
    )
  )
    return;
  return `${name}，${engineStatus(engine.status)}`;
}

export function taskFinished(task: Pick<TaskRecord, 'state'>) {
  return ['succeeded', 'failed', 'cancelled', 'rolled_back'].includes(task.state);
}
export function taskDuration(task: Pick<TaskRecord, 'state' | 'created_at' | 'updated_at'>) {
  if (!taskFinished(task)) return '尚未结束';
  const seconds = Math.max(0, (Date.parse(task.updated_at) - Date.parse(task.created_at)) / 1000);
  if (seconds < 60) return `${seconds.toFixed(1)} 秒`;
  if (seconds < 3600) return `${Math.floor(seconds / 60)} 分 ${Math.floor(seconds % 60)} 秒`;
  return `${Math.floor(seconds / 3600)} 小时 ${Math.floor((seconds % 3600) / 60)} 分`;
}
export function taskNote(
  task: Pick<
    TaskRecord,
    'blocked_reason' | 'state' | 'error_code' | 'diagnostic' | 'update_diagnostic' | 'relay_probe'
  >,
) {
  if (task.state === 'succeeded' && task.relay_probe) {
    const { listen, dial } = task.relay_probe;
    return `入口监听${probeStageLabel(listen)}，上游拨号${probeStageLabel(dial)}`;
  }
  if (task.state === 'queued' && task.blocked_reason === 'engine_profile_mismatch')
    return '当前单引擎模式不支持此任务。请恢复匹配的运行模式并重连，或取消排队任务。';
  if (task.state === 'queued' && task.blocked_reason === 'engine_unavailable')
    return '当前 Agent 未提供引擎管理能力。请核对运行模式、版本与平台后重新连接。';
  if (task.state === 'queued' && task.blocked_reason === 'waiting_certificate_staging')
    return '等待节点暂存指定版本的证书';
  if (task.state === 'failed') {
    if (task.update_diagnostic) return updateFailureNote(task.update_diagnostic, task.error_code);
    if (task.diagnostic) {
      const d = task.diagnostic;
      const details = [
        d.http_status !== undefined ? `HTTP ${d.http_status}` : '',
        d.exit_code !== undefined ? `退出码 ${d.exit_code}` : '',
      ].filter(Boolean);
      return `${engineStages[d.stage]}：${d.message}${details.length ? `（${details.join('，')}）` : ''}`;
    }
    if (task.error_code === 'engine_meter_counters_remaining')
      return engineSyncError(task.error_code);
    return (
      (
        {
          inspection_failed: '节点检查失败，可重新提交只读检查',
          traffic_period_changed: '计费周期已变化或账本不可用，请同步当前流量后重新校准',
          traffic_unavailable: '旧版节点的账本不可用或校准次数已用完，请核对账本和周期',
          traffic_calibration_limit: '本周期 64 次校准已用完，请在下个计费周期再试',
          traffic_ledger_unavailable: '节点流量账本异常，请检查 Agent 账本及采集状态',
          traffic_cycle_changed: '计费周期已变化，请同步新周期流量后再校准',
          engine_unsupported: '当前系统或引擎版本不支持此操作，请检查 Agent 和版本清单',
          engine_external: '发现同类第三方实例或归属不一致，请先人工核对，不能自动接管',
          engine_download_failed: '官方制品下载失败，请检查节点网络后重试安装',
          engine_checksum: '制品摘要不匹配，未安装该文件，请核对官方发行清单',
          engine_dependency_missing: '引擎缺少系统依赖，请查看诊断',
          engine_dependency_install_failed: '系统依赖安装失败',
          engine_binary_unusable: '引擎程序无法执行',
          engine_invalid_config: '配置预检未通过，请检查服务字段、自循环和依赖',
          engine_target_unreachable:
            '目标预检失败，请检查 DNS、目标端口和 TLS；Realm 可明确确认暂不可达风险',
          engine_port_conflict: '本地监听端口被占用，请调整草稿或处理占用进程',
          engine_start_failed: '引擎启动或健康检查失败，已尝试恢复旧状态，请核对节点',
          engine_rollback_failed: '恢复旧状态失败，引擎已标记异常，需要人工处理',
          engine_io_failed: '节点文件或系统服务操作失败，请检查权限和磁盘状态',
          engine_result_unknown: '执行结果未知，禁止盲目重试，请先核对引擎实际状态',

          engine_profile_mismatch:
            '排队期间单引擎模式不匹配，任务到期未派发。请核对运行模式后重新提交。',
          engine_unavailable: '排队期间缺少引擎管理能力，任务到期未派发。请核对 Agent 后重新提交。',
          deadline_exceeded: '任务已超过截止时间，请检查节点连接',
          update_failed: '更新准备失败，请检查节点日志和发布文件后重试',
          update_rolled_back: '新版启动失败，已恢复并确认旧版 Agent 正常运行',
          update_rollback_failed: '旧版 Agent 恢复失败，请登录节点检查管理服务',
          update_result_unknown: '更新结果未知，请核对节点实际运行版本',
          deadline_or_attempts_exhausted: '任务超时或已达到投递上限，请检查节点连接',
        } as Record<string, string>
      )[task.error_code] ?? '任务失败，请查看详情并检查节点状态'
    );
  }
  return (
    (
      {
        queued: '等待节点连接并领取任务',
        dispatched: '已派发，等待 Agent 确认接收',
        accepted: 'Agent 已接收，等待最终结果',
        running: 'Agent 正在执行，等待最终结果',
        succeeded: 'Agent 已回报执行成功',
        cancelled: '任务已取消',
        rolled_back: '任务已回滚',
      } as Record<string, string>
    )[task.state] ?? '未知任务状态，请刷新任务'
  );
}
