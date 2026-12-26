import type { Session } from './auth';
import { apiRequest } from './client';
import { taskStates } from './node-tasks';
import type { EngineRouting } from './outbounds';
import type { LandingRole } from './relays';
export interface EngineService {
  shared_users?: boolean;
  protocol?: 'socks5' | 'http' | 'shadowsocks' | 'hysteria2' | 'tuic' | 'udp';
  certificate_source?: 'panel';
  certificate_id?: string;
  method?: string;
  preset_id?: string;
  port_override?: number;
  target_override?: string;
  sni_override?: string;
  id: string;
  name: string;
  enabled: boolean;
  pending_delete: boolean;
  listen_host: string;
  listen_port: number;
  target_host: string;
  target_port: number;
  server_name: string;
  public_host: string;
  public_port: number;
  masquerade?: 'static' | 'proxy';
  masquerade_url?: string;
  masquerade_title?: string;
  masquerade_body?: string;
  obfs?: 'salamander';
  hopping_ports?: string;
  hop_interval?: number;
}
export const outboundIPModeLabels = {
  dual_stack: 'IPv4 + IPv6',
  ipv4_only: '仅 IPv4',
} as const;
export type OutboundIPMode = keyof typeof outboundIPModeLabels;
export interface EngineDraft {
  outbound_ip_mode?: OutboundIPMode;
  routing?: EngineRouting;
  version: number;
  services: EngineService[];
  updated_by: string;
  updated_at: string;
}
export interface EngineRecord {
  singbox_admission_capable?: boolean;
  quota_admission_state?:
    | 'pausing'
    | 'blocked'
    | 'resuming'
    | 'checking'
    | 'cleanup_pending'
    | 'meter_pending'
    | 'publication_required'
    | 'error';
  quota_admission_error?: string;
  quota_shared_paused?: number;
  quota_pauses?: Record<string, string>;
  quota_paused?: boolean;
  quota_sync_pending?: boolean;
  recovery_slot_available?: boolean;
  outbound_ip_mode_capable?: boolean;
  shared_grants?: Record<
    string,
    { confirmed: number; pending: number; meter_pending?: number; withdraw_pending?: number }
  >;
  shared_users_capable?: boolean;
  singbox_users_capable?: boolean;
  singbox_metering?: boolean;
  singbox_metering_drained?: boolean;
  realm_udp_capable?: boolean;
  socks5_capable?: boolean;
  http_capable?: boolean;
  ss_inbound_capable?: boolean;
  ss_outbound_capable?: boolean;
  hysteria2_capable?: boolean;
  hysteria2_options_capable?: boolean;
  hopping_capable?: boolean;
  tuic_capable?: boolean;
  certificate_capable?: boolean;
  reenrollment_check?: '' | 'pending' | 'unsupported' | 'failed' | 'mismatch';
  published_draft: EngineDraft | null;
  published_revision: number;
  sync_error_message?: string;
  last_error?: string;
  sync_state?: string;
  active_task_state?: string;
  blocked_reason?: string;
  sync_error?: string;
  id: string;
  node_id: string;
  name: string;
  version: string;
  ownership: string;
  status: string;
  observed_at: string;
  run_intent: string;
  desired_revision: number;
  observed_revision: number;
  external_connectivity: string;
  draft: EngineDraft;
}
export type EngineSummary = Omit<
  EngineRecord,
  'draft' | 'published_draft' | 'published_revision'
> & {
  published_revision: number;
  published_enabled_services: number;
  draft_version: number;
  service_count: number;
};
export const getEngine = (id: string, signal?: AbortSignal) =>
  apiRequest<EngineRecord>(`/engines/${encodeURIComponent(id)}`, { signal });
export type ServicePresence = {
  service_id: string;
  service_name: string;
  peer_count?: number;
  peers: string[];
  recent_peers: { ip: string; last_seen_at: string }[];
  assigned_user?: { id: string; username: string };
};
export type EnginePresenceSnapshot = {
  state: 'available' | 'unavailable' | 'stale';
  observed_at?: string;
  expires_at?: string;
  services: ServicePresence[];
};
export const getEnginePresence = (id: string, signal?: AbortSignal) =>
  apiRequest<EnginePresenceSnapshot>(`/engines/${encodeURIComponent(id)}/presence`, { signal });

export interface Connection {
  service_id: string;
  name: string;
  url: string;
  hopping_url?: string;
  revision: number;
  runtime_status: string;
  external_connectivity: string;
}
export const engineNames = ['sing-box', 'xray', 'realm'] as const;
export interface NodeEngineCatalog {
  engine_profile?: string;
  unavailable_engines?: string[];
  checked_at?: string;
  items: { blocked_reason?: string; name: string; minimum_version: string; versions: string[] }[];
}
const nodeEngineCatalogPath = (node: string) => `/nodes/${encodeURIComponent(node)}/engine-catalog`;
export const getNodeEngineCatalog = (node: string, signal: AbortSignal) =>
  apiRequest<NodeEngineCatalog>(nodeEngineCatalogPath(node), { signal });
export const refreshNodeEngineCatalog = (node: string, session: Session, signal: AbortSignal) =>
  apiRequest<NodeEngineCatalog>(`${nodeEngineCatalogPath(node)}/refresh`, {
    method: 'POST',
    csrfToken: session.csrf_token,
    signal,
    timeoutMs: 45000,
  });

const versionOrder = new Intl.Collator('en', { numeric: true });

export function engineUpgradeVersions(
  installed: string,
  entry: NodeEngineCatalog['items'][number],
) {
  const majorPrefix = `${entry.minimum_version.split('.')[0]}.`;
  if (
    !/^\d+\.\d+\.\d+$/.test(installed) ||
    !installed.startsWith(majorPrefix) ||
    versionOrder.compare(installed, entry.minimum_version) < 0
  )
    return [];
  return entry.versions.filter(
    (version) => version.startsWith(majorPrefix) && versionOrder.compare(version, installed) > 0,
  );
}

export const listEngines = (node: string, signal?: AbortSignal) =>
  apiRequest<{ items: EngineSummary[] }>(`/nodes/${node}/engines`, { signal });
export const saveDraft = (id: string, draft: EngineDraft, session: Session) =>
  apiRequest<EngineDraft>(`/engines/${id}/draft`, {
    method: 'PUT',
    csrfToken: session.csrf_token,
    json: {
      version: draft.version,
      services: draft.services,
      routing: draft.routing,
      outbound_ip_mode: draft.outbound_ip_mode,
    },
  });
export function supportsOutboundIPMode(engine: EngineRecord, draft: EngineDraft | null) {
  return draft?.outbound_ip_mode !== 'ipv4_only' || engine.outbound_ip_mode_capable === true;
}
export const installEngine = (
  node: string,
  name: string,
  key: string,
  session: Session,
  version: string,
  singboxMetering?: boolean,
) =>
  apiRequest<{ id: string }>(`/nodes/${node}/engines`, {
    method: 'POST',
    csrfToken: session.csrf_token,
    json: { name, version, idempotency_key: key, confirm: true, singbox_metering: singboxMetering },
  });
export interface RelayReview {
  engine_id: string;
  draft_version: number;
  published_revision: number;
  snapshot: string;
  items: {
    id: string;
    name: string;
    roles: LandingRole[];
    reasons: string[];
    draft_version: number;
    target_revision: number;
    serving_revision: number;
  }[];
}
export const getRelayImpacts = (
  id: string,
  rotate?: string,
  restore?: boolean,
  signal?: AbortSignal,
) =>
  apiRequest<RelayReview>(`/engines/${encodeURIComponent(id)}/relay-impacts`, {
    query: { rotate_service_id: rotate, restore_previous: restore || undefined },
    signal,
  });
export const engineAction = (
  engine: EngineRecord,
  operation: string,
  key: string,
  session: Session,
  options: {
    version?: string;
    include_config?: boolean;
    allow_unreachable?: boolean;
    restore_previous?: boolean;
    delete_services?: boolean;
    impact_snapshot?: string;
    rotate_service_id?: string;
    singbox_metering?: boolean;
  } = {},
) =>
  apiRequest<{ id?: string; local_only?: boolean }>(`/engines/${engine.id}/actions`, {
    method: 'POST',
    csrfToken: session.csrf_token,
    json: {
      operation,
      version: engine.version,
      draft_version: engine.draft.version,
      idempotency_key: key,
      confirm: true,
      ...options,
    },
  });
export const engineConnections = (id: string, session: Session) =>
  apiRequest<Connection[]>(`/engines/${id}/connections`, {
    method: 'POST',
    csrfToken: session.csrf_token,
  });
export function engineStatus(status: string) {
  return (
    (
      {
        not_installed: '未安装',
        installed: '已安装，尚未运行',
        running: '运行中',
        stopped: '已停止',
        unknown: '结果未知，需核对',
        degraded: '异常，需要恢复',
      } as Record<string, string>
    )[status] ?? '状态未知'
  );
}

export const retryEngineSync = (id: string, session: Session) =>
  apiRequest(`/engines/${id}/sync`, {
    responseType: 'void',
    method: 'POST',
    csrfToken: session.csrf_token,
  });
export function engineSyncError(code: string) {
  return (
    (
      {
        engine_config_unavailable: '配置文件无法读取、超过 32 KB，或与托管记录不一致。',
        engine_external: '发现第三方实例或资源归属不一致，请核对节点上的引擎归属。',
        engine_port_conflict: '端口冲突，请调整协议端口或节点覆盖后重试。',
        engine_unsupported: '当前引擎不支持目标配置，请调整协议参数。',
        engine_invalid_config: '配置校验失败，请调整协议参数。',
        engine_dependency_missing: '引擎缺少系统依赖。',
        engine_dependency_install_failed: '系统依赖安装失败。',
        engine_binary_unusable: '引擎程序无法执行。',
        engine_meter_counters_remaining:
          '节点仍有残留的 sing-box nftables 计量计数器。核对并处理残留后，重试同步。',
        engine_admission_unprotected:
          '节点两次确认拦截缺失，已启用兼容保护，可能重启引擎。请检查节点防火墙。',
        engine_admission_mismatch: '配额策略与当前配置不一致，请核对引擎和用户授权。',
        engine_admission_unavailable: '无法确认配额保护，请检查节点权限和计量健康。',
        engine_result_unknown: '执行结果未知，请先核对引擎，再重试同步。',
        task_cancelled: '排队任务已取消，可核对目标后重新同步。',
        deadline_exceeded: '执行超时，请先核对引擎，再重试同步。',
        engine_rollback_failed: '配置回滚失败，请先恢复引擎。',
      } as Record<string, string>
    )[code] ?? (code ? `同步失败（${code}）` : '同步失败，节点未返回具体原因。')
  );
}

export function engineTaskStatus(
  engine: Pick<EngineRecord, 'active_task_state' | 'blocked_reason'>,
) {
  if (engine.blocked_reason === 'engine_profile_mismatch') return '单引擎模式不匹配';
  if (engine.blocked_reason === 'engine_unavailable') return '等待引擎管理能力';
  if (engine.blocked_reason === 'waiting_certificate_staging') return '等待证书暂存';
  const state = engine.active_task_state;
  return state && taskStates[state] ? `任务${taskStates[state]}` : '任务待确认';
}

export function hasQuotaPause(engine: EngineRecord | EngineSummary) {
  return Boolean(
    engine.quota_admission_state ||
      engine.quota_shared_paused ||
      engine.quota_paused ||
      Object.keys(engine.quota_pauses ?? {}).length,
  );
}

function hasPublishedListener(engine: EngineRecord | EngineSummary) {
  return 'published_enabled_services' in engine
    ? engine.published_enabled_services > 0
    : engine.published_draft?.services.some((s) => s.enabled && !s.pending_delete);
}

export function engineStoppedUnexpectedly(engine: EngineRecord | EngineSummary) {
  return (
    engine.ownership === 'managed' &&
    engine.status === 'stopped' &&
    engine.run_intent === 'running' &&
    (!engine.quota_paused || engine.quota_admission_state === 'blocked') &&
    !engine.quota_sync_pending &&
    engine.sync_state !== 'syncing' &&
    !engine.reenrollment_check &&
    engine.observed_revision === engine.published_revision &&
    hasPublishedListener(engine)
  );
}

export function engineRuntimeStatus(engine: EngineRecord | EngineSummary, online = true) {
  if (engine.last_error === 'engine_external') return '归属冲突';
  if (engine.reenrollment_check === 'unsupported') return '待核对，Agent 或平台不支持';
  if (engine.reenrollment_check === 'mismatch') {
    return online ? `${engineStatus(engine.status)}，配置待核对` : '节点离线，配置待核对';
  }
  if (engine.reenrollment_check === 'failed') {
    return engine.last_error === 'deadline_exceeded' ? '核对超时，待重试' : '核对失败，待重试';
  }
  if (engine.reenrollment_check) return engine.active_task_state ? '正在核对引擎' : '等待节点核对';
  if (!online) return '节点离线，状态待确认';
  if (engine.sync_state === 'syncing') return engineTaskStatus(engine);
  if (engine.ownership === 'managed' && ['stopped', 'running'].includes(engine.status)) {
    if (engine.status === 'stopped' && engine.run_intent === 'stopped') return '管理员已停止';
    if (engine.quota_admission_state === 'error') return '配额保护异常';
    if (engine.quota_admission_state === 'publication_required') return '旧版暂停入口待发布';
    if (engine.quota_admission_state === 'meter_pending') return '已阻断，计量待核对';
    if (engine.quota_admission_state === 'cleanup_pending') return '已阻断，存量连接待清理';
    if (engine.quota_admission_state === 'checking') return '正在核对配额保护';
    if (engine.quota_admission_state === 'resuming') return '正在恢复用户转发';
    if (engine.quota_sync_pending)
      return engine.singbox_admission_capable ? '正在同步配额保护' : '配额保护待同步';
    if (engineStoppedUnexpectedly(engine)) return '进程异常停止，请核对引擎';
    if (engine.quota_admission_state === 'blocked' && engine.status === 'running') {
      if (engine.quota_paused) return '运行中，全部入口已暂停';
      if (engine.quota_shared_paused) return '运行中，已按用户阻断转发';
      return '运行中，部分入口已暂停';
    }
    if (engine.quota_paused) return '全部入口因配额暂停';
    if (engine.status === 'running' && hasQuotaPause(engine)) return '运行中，部分入口因配额暂停';
    if (engine.status === 'stopped' && hasPublishedListener(engine) === false) return '无启用入口';
  }
  return engineStatus(engine.status);
}

export function canOperateEngine(engine: EngineRecord) {
  return (
    !engine.reenrollment_check &&
    engine.ownership === 'managed' &&
    engine.last_error !== 'engine_external' &&
    engine.sync_state !== 'syncing' &&
    ['installed', 'running', 'stopped'].includes(engine.status)
  );
}

export interface EngineConfigurationResult {
  task_id: string;
  state: string;
  captured_at: string;
  runtime_status: string;
  error_code: string;
  configuration: { revision: number; files: { name: string; content: string }[] } | null;
}
export const engineConfiguration = (id: string, task: string, signal?: AbortSignal) =>
  apiRequest<EngineConfigurationResult>(
    `/engines/${encodeURIComponent(id)}/configuration/${encodeURIComponent(task)}`,
    { signal },
  );

export interface ManagedEngineRecovery {
  state: string;
  error_code?: string;
  engine_id?: string;
  name: string;
  version?: string;
  status?: string;
  run_intent?: string;
  revision?: number;
  configured: boolean;
  recovered: boolean;
  services: { id: string; name: string; enabled: boolean; listen_port: number }[];
}

const recoveryPath = (node: string) => `/nodes/${encodeURIComponent(node)}/engine-recovery`;

export const startManagedEngineRecovery = (
  node: string,
  name: string,
  key: string,
  session: Session,
) =>
  apiRequest<{ id: string }>(recoveryPath(node), {
    method: 'POST',
    csrfToken: session.csrf_token,
    json: { name, idempotency_key: key },
  });

export const previewManagedEngineRecovery = (node: string, task: string, signal?: AbortSignal) =>
  apiRequest<ManagedEngineRecovery>(`${recoveryPath(node)}/${encodeURIComponent(task)}`, {
    signal,
  });

export const confirmManagedEngineRecovery = (node: string, task: string, session: Session) =>
  apiRequest<{ engine_id: string }>(`${recoveryPath(node)}/${encodeURIComponent(task)}`, {
    method: 'POST',
    csrfToken: session.csrf_token,
    json: { confirm: true },
  });
