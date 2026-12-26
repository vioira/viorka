import type { ServiceConnectivity, ServiceRef, SubscriptionService } from '@/api/subscriptions';
import type { BadgeTone } from '@/components/arc/badge/badge';
import { endpointText, localTime, publicProbeDetailText } from '@/components/proxy/relay-meta';

export const serviceRefKey = (item: ServiceRef) =>
  `${item.node_id}:${item.engine_id}:${item.service_id}`;

export const subscriptionServiceTitle = (item: SubscriptionService) =>
  serviceTitle(item.service_name, item.service_id, item.reason, item.entry_type === 'relay');

export function candidateType(item: SubscriptionService) {
  if (item.entry_type === 'relay') return 'Realm 中转';
  return item.shared_users ? '共享独立凭据' : '服务级凭据';
}

export function candidateEndpoint(item: SubscriptionService) {
  const endpoint =
    item.public_host && item.public_port
      ? endpointText({ host: item.public_host, port: item.public_port })
      : '';
  return [item.node_name || item.node_id, item.engine, endpoint].filter(Boolean).join(' / ');
}

export const serviceDisplayLabel = (item: SubscriptionService) =>
  [
    item.node_name || item.node_id,
    subscriptionServiceTitle(item),
    ...(item.entry_type === 'relay' ? ['中转'] : []),
  ].join(' / ');

const unavailableReasons: Record<string, string> = {
  member_disabled: '账号已禁用',
  subscription_missing: '尚未开通个人订阅',
  subscription_revoked: '订阅链接已吊销，请重新签发',
  subscription_expired: '订阅已到期',
  subscription_exhausted: '订阅额度已用尽',
  relay_expired: '中转额度已到期',
  relay_exhausted: '中转额度已用尽',
  grant_pending: '等待节点确认个人凭据',
  grant_suspended: '个人授权已暂停',
  listener_quota_paused: '入口已暂停，等待节点确认恢复',
  grant_failed: '节点未确认变更，等待核对',
  grant_credentials_incomplete: '个人凭据不完整，请管理员核对授权或轮换凭据',
  grant_meter_stale: '等待节点上报本账期内最近 10 分钟的计量读数',
  grant_withdraw_pending: '已停止分发，等待节点撤销凭据并结算尾量',
  node_offline: '节点 Agent 离线，等待重连并确认授权',
  service_disabled: '管理员已停用入口',
  listener_disabled: '入口已启用，等待节点恢复监听',
  listener_meter_waiting: '等待首次计量，收到本次分配的有效读数后才能导出',
  listener_meter_stale: '计量已过期，等待节点上报本账期内最近 10 分钟的流量读数',
  service_pending_delete: '入口正在删除，等待节点确认',
  service_missing: '已应用配置中找不到此服务，请核对发布记录',
  service_config_mismatch: '节点配置与已发布入口不一致，请核对后重新发布',
  service_credentials_incomplete: '已应用的服务凭据不完整，请核对发布记录',
  engine_unmanaged: '引擎未由面板托管',
  engine_not_installed: '引擎尚未安装',
  engine_uninstalling: '引擎正在卸载，暂时无法分配此服务',
  engine_target_missing: '缺少引擎发布配置，请核对发布记录',
  engine_stopped: '引擎已设置为停止，等待管理员启动',
  engine_not_running: '节点尚未确认引擎运行',
  engine_sync_failed: '引擎配置同步失败，请检查最近的发布任务',
  engine_sync_pending: '等待节点完成配置同步',
  engine_revision_mismatch: '节点确认的配置版本与发布版本不一致',
  apply_unconfirmed: '等待节点确认首次发布',
  service_unpublished: '入口尚未发布',
  shared_users_unsupported: '节点未声明此协议的共享开户能力',
  public_endpoint_required: '已发布配置缺少公网入口，请填写地址和端口后发布',
  public_endpoint_invalid: '公网地址或端口无效，请核对后重新发布',
  draft: '中转线路尚未发布',
  disabled: '中转线路已停用',
  relay_unassigned_pending: '已解除分配，等待节点限制新连接',
  relay_unassigned: '已解除分配，节点已限制新连接',
  quota_suspending: '已停止分发，等待节点限制这条线路的新连接',
  relay_admission_unavailable: '节点缺少逐线路准入能力',
  exclusive_relay_required: '请先将这条中转线路分配给普通用户',
  quota_suspended: '用户中转额度已暂停',
  awaiting_public: '待入口公网检测通过后导出',
  public_mapping_changed: '公网端点授权已变化',
  public_failed: '请核对中转监听和公网端口映射',
  probe_unavailable: '等待可用探测点重新检查入口',
  awaiting_apply: '中转配置尚未确认',
  relay_apply_failed: '中转发布失败，请检查发布任务',
  relay_apply_cancelled: '中转发布已取消，请重新发布',
  probe_unconfirmed: '入口 Agent 未能核对生效规则',
  runtime_unconfirmed: '中转实例运行状态待核对',
  landing_unavailable: '落地运行状态待核对',
  landing_not_assigned: '订阅尚未关联此线路的落地服务',
  landing_changed: '落地连接参数已变化',
  service_removed: '服务已删除，请移除或重新选择',
  permission_lost: '节点导出权限已失效',
  restore_verification_required: '等待恢复核对',
  restore_endpoint_confirmation_required: '等待确认公网入口',
  service_unavailable: '无法生成连接信息，请核对已发布配置',
};

export function unavailableReasonLabel(reason: string, detail?: string) {
  if (detail && (reason === 'public_failed' || reason === 'probe_unavailable')) {
    return publicProbeDetailText(detail);
  }
  if (reason.startsWith('landing_') && !unavailableReasons[reason]) {
    const cause = unavailableReasons[reason.slice('landing_'.length)];
    if (cause) return `落地服务受限，${cause}`;
  }
  return unavailableReasons[reason] ?? '服务不可用';
}

export function serviceTitle(name: string, id: string, reason?: string, relay = false) {
  if (name && !(name === id && /^[0-9a-f-]{36}$/i.test(id))) return name;
  const kind = relay ? '中转线路' : '服务';
  return `${reason === 'service_removed' ? '已移除的' : ''}${kind}（${id.slice(0, 8)}）`;
}

// Export eligibility is independent of the most recent transport observation.
export function connectivityLabel(
  item: ServiceConnectivity & { protocol?: string; reason?: string },
) {
  const labels: string[] = [];
  if (item.node_offline && item.reason !== 'node_offline') labels.push('节点 Agent 离线');
  if (!item.node_offline && item.runtime_status && !item.reason?.startsWith('engine_')) {
    if (item.runtime_status === 'stopped') labels.push('引擎已停止');
    else if (item.runtime_status !== 'running') labels.push('引擎运行状态待确认');
  }
  const transport =
    item.protocol === 'hysteria2' || item.protocol === 'tuic' ? 'QUIC 响应' : 'TCP 建连';
  switch (item.external_connectivity) {
    case 'passed':
    case 'stale':
      if (!item.verified_at || !Number.isFinite(Date.parse(item.verified_at))) {
        labels.push('公网连通性未验证');
        break;
      }
      labels.push(`公网 ${transport}通过 ${localTime(item.verified_at)}`);
      if (item.external_connectivity === 'stale') labels.push('结果已超过 24 小时');
      if (item.probe_detail) labels.push('复测未通过，等待重试');
      break;
    case 'pending':
      labels.push('公网检测中');
      break;
    case 'failed':
      labels.push(`公网 ${transport}检测失败`);
      break;
    case 'unavailable':
      labels.push('公网探测点不可用');
      break;
    default:
      labels.push('公网连通性未验证');
  }
  return labels.join(' / ');
}

export function grantStatusBadge(
  status: string,
  reason: string | undefined,
  availableLabel = '可导出',
  pendingLabel = '待确认',
): { label: string; tone: BadgeTone } {
  if (status === 'available') return { label: availableLabel, tone: 'success' };
  if (reason === 'grant_suspended' || reason === 'listener_quota_paused')
    return { label: '已暂停', tone: 'danger' };
  if (reason === 'grant_meter_stale') return { label: '等待计量', tone: 'neutral' };
  if (reason === 'listener_meter_waiting') return { label: '等待首次计量', tone: 'neutral' };
  if (reason === 'listener_meter_stale') return { label: '计量已过期', tone: 'warning' };
  if (reason === 'grant_withdraw_pending') return { label: '待撤销', tone: 'warning' };
  if (status === 'pending') return { label: pendingLabel, tone: 'warning' };
  return { label: '不可导出', tone: 'danger' };
}

export const accessResultTone = (code: string): BadgeTone => {
  if (code === 'ok') return 'success';
  if (code === 'unrecognized') return 'warning';
  if (code === 'no_services' || code === 'forbidden' || code === 'unavailable') return 'danger';
  return 'neutral';
};
