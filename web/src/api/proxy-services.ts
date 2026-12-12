import { apiRequest } from './client';
import type { EngineRecord, EngineService } from './engines';
import type { NodeRecord } from './nodes';
import type { LandingRole } from './relays';

export type ServiceNode = Pick<NodeRecord, 'id' | 'name' | 'state' | 'last_seen_at'> & {
  can_manage: boolean;
};
export type ServiceItem = {
  id: string;
  node: ServiceNode;
  engine: Pick<
    EngineRecord,
    | 'id'
    | 'name'
    | 'version'
    | 'status'
    | 'sync_state'
    | 'sync_error'
    | 'sync_error_message'
    | 'desired_revision'
    | 'observed_revision'
  > & { draft_version: number };
  service: EngineService;
  published_endpoint?: { host: string; port: number };
  protocol: string;
  preset_name: string;
  runtime: 'unknown' | 'running' | 'degraded' | 'stopped' | 'unpublished';
  configuration: 'pending_delete' | 'draft' | 'failed' | 'pending' | 'synced' | 'unpublished';
  draft_changed: boolean;
  relay_eligible: boolean;
  relay_summary: {
    total: number;
    available: number;
    attention: number;
    pending: number;
    role?: LandingRole;
  };
  shared_users_capable: boolean;
  shared_users_unsupported_reason?: string;
  authorized_user_count: number;
  confirmed_user_count: number;
  pending_user_count: number;
};
export type ServiceGrantUser = {
  subscription_revoked?: boolean;
  user_id: string;
  username: string;
  email: string;
  disabled: boolean;
  shared_users: boolean;
  grant_version: number;
  observed_version: number;
  status: string;
  reason: string;
  meter_sampled_at?: string;
  meter_gap?: boolean;
  used_bytes: number;
};
export type ServiceGrants = {
  engine_id: string;
  service_id: string;
  shared_users_capable: boolean;
  shared_users_unsupported_reason?: string;
  items: ServiceGrantUser[];
};
type ServiceList = {
  items: ServiceItem[];
  selected?: ServiceItem;
  total: number;
  counts: { all: number; running: number; pending: number; attention: number };
  nodes: ServiceNode[];
  restricted: boolean;
  managed_relay_count: number;
};
export type ServiceFilters = {
  status?: 'running' | 'pending' | 'attention';
  access?: 'direct' | 'relayed';
  engine?: string;
  node?: string;
  q?: string;
};
export const listProxyServices = (
  query: ServiceFilters & { pageIndex?: number; pageSize?: number; selected?: string },
  signal: AbortSignal,
) => apiRequest<ServiceList>('/proxy/services', { query, signal });

export const listProxyServiceGrants = (engineId: string, serviceId: string, signal?: AbortSignal) =>
  apiRequest<ServiceGrants>(
    `/proxy/services/${encodeURIComponent(engineId)}/${encodeURIComponent(serviceId)}/grants`,
    { signal },
  );
