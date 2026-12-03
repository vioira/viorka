import type { ServiceRef, SubscriptionService } from '@/api/subscriptions';
import type { BadgeTone } from '@/components/arc/badge/badge';

export const serviceRefKey = (item: ServiceRef) =>
  `${item.node_id}:${item.engine_id}:${item.service_id}`;

export const serviceDisplayLabel = (item: SubscriptionService) =>
  [
    item.node_name || item.node_id,
    item.service_name || item.service_id,
    ...(item.entry_type === 'relay' ? ['中转'] : []),
  ].join(' / ');

const unavailableReasons: Record<string, string> = {
  grant_pending: '等待节点确认个人凭据',
  grant_suspended: '个人授权已暂停',
  grant_failed: '节点未确认变更，等待核对',
  grant_meter_stale: '等待节点上报当前凭据的计量读数',
  grant_withdraw_pending: '已停止分发，等待节点撤销凭据并结算尾量',
  node_offline: '节点离线，等待重连',
  service_disabled: '管理员已停用入口',
  service_unpublished: '入口尚未发布',
  shared_users_unsupported: '节点未声明此协议的共享开户能力',
  public_endpoint_required: '尚未配置公网端点',
  disabled: '中转线路已停用',
  relay_unassigned_pending: '已解除分配，等待节点限制新连接',
  relay_unassigned: '已解除分配，节点已限制新连接',
  quota_suspending: '已停止分发，等待节点限制这条线路的新连接',
  relay_admission_unavailable: '节点缺少逐线路准入能力',
  exclusive_relay_required: '请先将这条中转线路分配给普通用户',
  quota_suspended: '用户中转额度已暂停',
  awaiting_public: '等待中转公网检测',
  public_mapping_changed: '公网端点授权已变化',
  public_failed: '中转公网检测失败',
  probe_unavailable: '公网探测点不可用',
  awaiting_apply: '中转配置尚未确认',
  probe_unconfirmed: '入口 Agent 未能核对生效规则',
  runtime_unconfirmed: '中转实例运行状态待核对',
  landing_unavailable: '落地运行状态待核对',
  landing_changed: '落地连接参数已变化',
  service_removed: '服务已删除，请移除或重新选择',
  permission_lost: '节点导出权限已失效',
  restore_verification_required: '等待恢复核对',
  restore_endpoint_confirmation_required: '等待确认公网入口',
  service_unavailable: '服务停用或公网入口不可用',
};

export const unavailableReasonLabel = (reason: string) =>
  unavailableReasons[reason] ?? '服务不可用';

export function grantStatusBadge(
  status: string,
  reason: string | undefined,
  availableLabel: string,
  pendingLabel = '待确认',
): { label: string; tone: BadgeTone } {
  if (status === 'available') return { label: availableLabel, tone: 'success' };
  if (reason === 'grant_suspended') return { label: '已暂停', tone: 'danger' };
  if (reason === 'grant_meter_stale') return { label: '等待计量', tone: 'neutral' };
  if (reason === 'grant_withdraw_pending') return { label: '待撤销', tone: 'warning' };
  if (status === 'pending') return { label: pendingLabel, tone: 'warning' };
  return { label: '不可用', tone: 'danger' };
}

export const accessResultTone = (code: string): BadgeTone => {
  if (code === 'ok') return 'success';
  if (code === 'unrecognized') return 'warning';
  if (code === 'no_services' || code === 'forbidden' || code === 'unavailable') return 'danger';
  return 'neutral';
};
