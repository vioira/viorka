import { formatIPRegion } from '@/utils/ip-region';
import type { Session } from './auth';
import { ApiError, apiRequest } from './client';
import { isMetricSummary, type MetricSummary } from './metric-summary';
import { isMonitoringSnapshot, type MonitoringSnapshot } from './monitoring';
import { isNodeBilling, type NodeBilling } from './node-billing';
import { type Page, readAllPages } from './pagination';

export type NodeInventory = {
  sampled_at: string;
  os_id: string;
  os_name: string;
  os_version: string;
  public_ipv4: string;
  public_ipv6: string;
  errors: string[];
};

function isInventory(value: unknown): value is NodeInventory {
  if (!value || typeof value !== 'object') return false;
  const v = value as Record<string, unknown>;
  return (
    ['sampled_at', 'os_id', 'os_name', 'os_version', 'public_ipv4', 'public_ipv6'].every(
      (key) => typeof v[key] === 'string',
    ) &&
    Number.isFinite(Date.parse(v.sampled_at as string)) &&
    Array.isArray(v.errors) &&
    v.errors.every((e) => typeof e === 'string')
  );
}

export type NodeLocation = {
  country_code: string;
  subdivision: string;
  city: string;
};

function isLocation(value: unknown): value is NodeLocation {
  if (!value || typeof value !== 'object') return false;
  const v = value as Record<string, unknown>;
  return (
    typeof v.country_code === 'string' &&
    /^(?:[A-Z]{2})?$/.test(v.country_code) &&
    typeof v.subdivision === 'string' &&
    v.subdivision.length <= 256 &&
    typeof v.city === 'string' &&
    v.city.length <= 256
  );
}

export function nodeRegion(location?: NodeLocation): string {
  return formatIPRegion(
    location?.country_code,
    location?.city.trim() || location?.subdivision.trim(),
  );
}

export const originMigrationLabels = {
  pending: '等待新地址确认',
  confirmed: '已连接新地址',
  upgrade_required: '地址迁移需升级 Agent',
} as const;

const engineRecoveryStates = ['unsupported', 'disconnected', 'ready'] as const;
export type EngineRecoveryState = (typeof engineRecoveryStates)[number];

export type EngineProfile = 'sing-box' | 'xray' | 'realm';

export type NodeRecord = {
  engine_profile?: EngineProfile;
  cpu_cores?: number;
  engine_capable?: boolean;
  certificate_capable?: boolean;
  singbox_users_capable?: boolean;
  engine_recovery_state?: EngineRecoveryState;
  domain?: string;
  categories?: import('./public-status').Category[];
  billing?: NodeBilling;
  uptime_seconds?: number;
  uptime_sampled_at?: string;
  origin_migration?: keyof typeof originMigrationLabels;
  engines?: { name: string; version: string; verification_pending?: boolean }[];
  location?: NodeLocation;
  inventory?: NodeInventory;
  monitoring?: MonitoringSnapshot;
  id: string;
  name: string;
  kind: string;
  state: string;
  last_seen_at: string;
  os: string;
  arch: string;
  agent_version: string;
};

export function nodeEngineLabel(
  node: Pick<NodeRecord, 'state' | 'engine_capable' | 'engine_profile'>,
) {
  if (node.state !== 'online' || node.engine_capable === undefined) return;
  if (node.engine_capable && node.engine_profile) return `仅 ${node.engine_profile}`;
  return node.engine_capable ? '可管理引擎' : '无引擎管理';
}

export function defaultPublicHost(node: Pick<NodeRecord, 'domain' | 'inventory'>): string {
  return node.domain || node.inventory?.public_ipv4 || node.inventory?.public_ipv6 || '';
}

export type NodeListItem = Omit<NodeRecord, 'monitoring'> & { metrics?: MetricSummary };

export type NodeOption = Pick<NodeRecord, 'id' | 'name'>;

export async function listNodeOptions(
  pageIndex: number,
  q: string,
  signal: AbortSignal,
  pageSize = 20,
): Promise<Page<NodeOption>> {
  const page = await apiRequest<Page<NodeOption>>('/node-options', {
    query: { pageIndex, pageSize, q: q || undefined },
    signal,
  });
  if (
    page.items.length > pageSize ||
    page.items.some(
      (item) =>
        typeof item?.id !== 'string' ||
        !/^[A-Za-z0-9_-]{1,128}$/.test(item.id) ||
        typeof item.name !== 'string',
    )
  )
    throw new ApiError('节点筛选项格式无效，请重新加载。', 'invalid-response');
  return page;
}

export const NODE_PAGE_SIZE = 50;
export async function listNodes(
  pageIndex = 1,
  signal?: AbortSignal,
  pageSize = NODE_PAGE_SIZE,
  includeMetrics = true,
) {
  const response = await apiRequest<{ items?: unknown; total: number } | null>('/nodes', {
    query: { pageIndex, pageSize, ...(includeMetrics ? {} : { metrics: false }) },
    signal,
  });
  if (!response || !Array.isArray(response.items))
    throw new ApiError('节点数据格式无效，请刷新重试。', 'invalid-response');
  return {
    total: response.total,
    items: response.items.map((value: unknown) => {
      const node = parseNode(value) as NodeListItem;
      if (node.metrics !== undefined && !isMetricSummary(node.metrics))
        throw new ApiError('节点指标摘要格式无效，请刷新重试。', 'invalid-response');
      return node;
    }),
  };
}

export async function listAllNodes(
  signal?: AbortSignal,
  includeMetrics = true,
  batchSize = NODE_PAGE_SIZE,
): Promise<NodeListItem[]> {
  return readAllPages(
    batchSize,
    (index, size) => listNodes(index, signal, size, includeMetrics),
    (node) => node.id,
  );
}

export function parseNode(value: unknown): NodeRecord {
  if (!value || typeof value !== 'object')
    throw new ApiError('节点数据格式无效，请刷新重试。', 'invalid-response');
  const item = value as Record<string, unknown>;
  const fields = ['id', 'name', 'kind', 'state', 'last_seen_at', 'os', 'arch', 'agent_version'];
  if (
    fields.some((key) => typeof item[key] !== 'string') ||
    !item.id ||
    (item.cpu_cores !== undefined &&
      (!Number.isSafeInteger(item.cpu_cores) ||
        (item.cpu_cores as number) < 1 ||
        (item.cpu_cores as number) > 65536)) ||
    (item.engine_profile !== undefined &&
      (item.engine_capable !== true ||
        item.state !== 'online' ||
        !['sing-box', 'xray', 'realm'].some((name) => name === item.engine_profile))) ||
    (item.engine_capable !== undefined && typeof item.engine_capable !== 'boolean') ||
    (item.certificate_capable !== undefined && typeof item.certificate_capable !== 'boolean') ||
    (item.singbox_users_capable !== undefined && typeof item.singbox_users_capable !== 'boolean') ||
    (item.engine_recovery_state !== undefined &&
      !engineRecoveryStates.some((state) => state === item.engine_recovery_state)) ||
    (item.domain !== undefined && typeof item.domain !== 'string') ||
    (item.billing !== undefined && !isNodeBilling(item.billing)) ||
    (item.uptime_seconds === undefined) !== (item.uptime_sampled_at === undefined) ||
    (item.uptime_seconds !== undefined &&
      (typeof item.uptime_seconds !== 'number' ||
        !Number.isFinite(item.uptime_seconds) ||
        item.uptime_seconds < 0 ||
        typeof item.uptime_sampled_at !== 'string' ||
        !Number.isFinite(Date.parse(item.uptime_sampled_at)))) ||
    (item.origin_migration !== undefined &&
      (typeof item.origin_migration !== 'string' ||
        !Object.hasOwn(originMigrationLabels, item.origin_migration))) ||
    (item.engines !== undefined &&
      (!Array.isArray(item.engines) ||
        !item.engines.every(
          (e) =>
            e &&
            typeof e.name === 'string' &&
            typeof e.version === 'string' &&
            (e.verification_pending === undefined || typeof e.verification_pending === 'boolean'),
        ))) ||
    (item.inventory !== undefined && !isInventory(item.inventory)) ||
    (item.location !== undefined && !isLocation(item.location)) ||
    (item.monitoring !== undefined && !isMonitoringSnapshot(item.monitoring)) ||
    (item.last_seen_at && !Number.isFinite(Date.parse(item.last_seen_at as string)))
  )
    throw new ApiError('节点数据格式无效，请刷新重试。', 'invalid-response');
  return value as NodeRecord;
}

const nodeTimeFormat = new Intl.DateTimeFormat('zh-CN', {
  year: 'numeric',
  month: 'numeric',
  day: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hour12: false,
});

export const nodeKind = (kind: string) => ({ vps: '公网 VPS', nat: 'NAT VPS' })[kind] ?? kind;
export const nodeState = (state: string) =>
  ({ online: '在线', offline: '离线', disabled: '已禁用', pending: '待注册' })[state] ?? '未知';
export const nodeTime = (value: string) =>
  value ? nodeTimeFormat.format(new Date(value)) : '尚未上报';

export async function getNode(id: string, signal?: AbortSignal): Promise<NodeRecord> {
  const node = parseNode(await apiRequest<unknown>(`/nodes/${encodeURIComponent(id)}`, { signal }));
  if (node.id !== id) throw new ApiError('节点身份不匹配，请刷新重试。', 'invalid-response');
  return node;
}

export async function getNodeMetrics(id: string, signal: AbortSignal) {
  const snapshot = await apiRequest<unknown>(`/nodes/${encodeURIComponent(id)}/metrics`, {
    signal,
  });
  if (!isMonitoringSnapshot(snapshot))
    throw new ApiError('监控快照格式无效，请重新同步。', 'invalid-response');
  return snapshot;
}

export async function recheckSingboxMetering(
  id: string,
  session: Session,
  signal?: AbortSignal,
): Promise<boolean> {
  const result = await apiRequest<{ singbox_users_capable?: unknown } | null>(
    `/nodes/${encodeURIComponent(id)}/singbox-metering-check`,
    { method: 'POST', csrfToken: session.csrf_token, signal, timeoutMs: 25000 },
  );
  if (typeof result?.singbox_users_capable !== 'boolean')
    throw new ApiError('环境检测结果格式无效，请重试。', 'invalid-response');
  return result.singbox_users_capable;
}

export function canRetireOfflineNode(node: Pick<NodeRecord, 'state'>) {
  return node.state === 'offline' || node.state === 'disabled';
}

type DeleteNodeOptions = { retireOffline?: boolean };

export async function deleteNode(
  id: string,
  session: Session,
  options?: DeleteNodeOptions,
): Promise<void> {
  if (!id) throw new ApiError('节点标识缺失，请刷新后重试。', 'invalid-response');
  if (options?.retireOffline) {
    const { failed } = await batchDeleteNodes([id], session, options);
    const failure = failed[0];
    if (failure) throw new ApiError(failure.message, 'http', undefined, failure.code);
    return;
  }
  await apiRequest(`/nodes/${encodeURIComponent(id)}`, {
    method: 'DELETE',
    csrfToken: session.csrf_token,
    responseType: 'void',
  });
}

export const MAX_BATCH_DELETE_NODES = 256;

export type BatchDeleteNodeFailure = {
  id: string;
  code: string;
  message: string;
};

export type BatchDeleteNodesResult = {
  deleted_ids: string[];
  failed: BatchDeleteNodeFailure[];
};

function parseBatchDeleteResult(value: unknown, requested: string[]): BatchDeleteNodesResult {
  if (!value || typeof value !== 'object') {
    throw new ApiError('批量删除结果格式无效，请刷新节点核对状态。', 'invalid-response');
  }
  const v = value as Record<string, unknown>;
  if (
    !Array.isArray(v.deleted_ids) ||
    !v.deleted_ids.every((id) => typeof id === 'string' && id.length > 0) ||
    !Array.isArray(v.failed) ||
    !v.failed.every(
      (item) =>
        item &&
        typeof item === 'object' &&
        typeof (item as Record<string, unknown>).id === 'string' &&
        typeof (item as Record<string, unknown>).code === 'string' &&
        typeof (item as Record<string, unknown>).message === 'string',
    )
  ) {
    throw new ApiError('批量删除结果格式无效，请刷新节点核对状态。', 'invalid-response');
  }
  const result = {
    deleted_ids: v.deleted_ids as string[],
    failed: v.failed as BatchDeleteNodeFailure[],
  };
  const remaining = new Set(requested);
  const reported = [...result.deleted_ids, ...result.failed.map((item) => item.id)];
  if (!reported.every((id) => remaining.delete(id)) || remaining.size !== 0) {
    throw new ApiError('批量删除结果与所选节点不匹配，请刷新节点核对状态。', 'invalid-response');
  }
  return result;
}

export async function batchDeleteNodes(
  ids: string[],
  session: Session,
  options?: DeleteNodeOptions,
): Promise<BatchDeleteNodesResult> {
  const uniqueIds = [...new Set(ids.filter((id) => id.length > 0))];
  if (!uniqueIds.length) {
    return { deleted_ids: [], failed: [] };
  }
  const deleted: string[] = [];
  const failed: BatchDeleteNodeFailure[] = [];
  for (let offset = 0; offset < uniqueIds.length; offset += MAX_BATCH_DELETE_NODES) {
    const chunk = uniqueIds.slice(offset, offset + MAX_BATCH_DELETE_NODES);
    try {
      const raw = await apiRequest<unknown>('/nodes/batch-delete', {
        method: 'POST',
        csrfToken: session.csrf_token,
        json: { node_ids: chunk, retire_offline: options?.retireOffline || undefined },
        timeoutMs: 30000,
      });
      const parsed = parseBatchDeleteResult(raw, chunk);
      deleted.push(...parsed.deleted_ids);
      failed.push(...parsed.failed);
    } catch (cause) {
      if (deleted.length === 0 && failed.length === 0) {
        throw cause;
      }
      const message = cause instanceof Error ? cause.message : '服务暂不可用，请刷新后重试。';
      const code = cause instanceof ApiError && cause.code ? cause.code : 'unavailable';
      for (const remaining of uniqueIds.slice(offset)) {
        failed.push({ id: remaining, code, message });
      }
      break;
    }
  }
  return { deleted_ids: deleted, failed };
}

export async function renameNode(
  id: string,
  name: string,
  expectedName: string,
  session: Session,
): Promise<void> {
  await apiRequest(`/nodes/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    csrfToken: session.csrf_token,
    json: { name: name.trim(), expected_name: expectedName },
    responseType: 'void',
  });
}
