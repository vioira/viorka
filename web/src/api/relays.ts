import type { Session } from './auth';
import { apiRequest } from './client';
import type { EngineRecord } from './engines';
import { readAllPages } from './pagination';
import type { PresetConfig } from './protocol-presets';
import type { SubscriptionService } from './subscriptions';

export interface Endpoint {
  host: string;
  port: number;
}
export interface RelayEdit {
  name: string;
  engine_id: string;
  landing_engine_id: string;
  landing_service_id: string;
  version: number;
  landing_revision: number;
  public: Endpoint;
  listen: Endpoint;
}
export interface RelayPath extends RelayEdit {
  billing_owner?: string;
  landing_protocol?: PresetConfig['protocol'];
  dial: Endpoint;
  landing_listen: Endpoint;
  landing_name: string;
}
export interface RelayPublicProbe {
  address: string;
  id: string;
  revision: number;
  endpoint: Endpoint;
  state: 'queued' | 'checking' | 'passed' | 'failed' | 'unavailable';
  source: string;
  detail: string;
  at: string;
}
export interface RelayCredentialReview {
  draft_version: number;
  target_revision: number;
  landing_revision: number;
}
export type LandingRole = 'serving' | 'target' | 'draft';
export const landingLabels: Record<LandingRole, string> = {
  serving: '当前生效',
  target: '已发布目标',
  draft: '仅草稿',
};
export function relayPaths(r: RelaySummary) {
  if (r.cleanup_only) return [];
  return [r.serving_path, r.published, r.draft].filter((p): p is RelayPathSummary => !!p);
}
export function landingRole(
  r: RelaySummary,
  engine: string,
  service?: string,
): LandingRole | undefined {
  if (r.cleanup_only) return;
  const matches = (p?: RelayPathSummary) =>
    p?.landing_engine_id === engine && (service === undefined || p.landing_service_id === service);
  if (matches(r.serving_path)) return 'serving';
  if (matches(r.published)) return 'target';
  if (matches(r.draft)) return 'draft';
}
export interface RelayRoute {
  credential_review?: RelayCredentialReview;
  public_probe?: RelayPublicProbe;
  publish_base?: { revision: number; draft_version: number; starts_realm: boolean };
  serving_revision: number;
  serving_path?: RelayPath;
  verified_at: string;
  public_stale: boolean;
  online: boolean;
  applied_running: boolean;
  cleanup_only: boolean;
  probe_capable: boolean;
  probe?: {
    task_id: string;
    state: string;
    at: string;
    listen: string;
    dial: string;
    error_code: string;
  };
  id: string;
  entry_node: string;
  entry_name: string;
  draft: RelayPath;
  published?: RelayPath;
  target_revision: number;
  observed_revision: number;
  observed_at: string;
  stopped_at: string;
  removed_at: string;
  task_id: string;
  task_state: string;
  task_at: string;
  error_code: string;
  reason: string;
  can_manage: boolean;
  affected: string[];
}
export interface RelayEntry {
  udp_capable: boolean;
  domain?: string;
  id: string;
  node_id: string;
  name: string;
  public_host: string;
}
export type RelayPathSummary = Omit<
  RelayPath,
  'billing_owner' | 'landing_listen' | 'landing_revision'
>;
export type RelaySummary = Pick<
  RelayRoute,
  | 'id'
  | 'entry_node'
  | 'entry_name'
  | 'serving_revision'
  | 'target_revision'
  | 'observed_revision'
  | 'online'
  | 'public_stale'
  | 'applied_running'
  | 'task_state'
  | 'stopped_at'
  | 'removed_at'
  | 'reason'
  | 'can_manage'
  | 'cleanup_only'
> & {
  draft: RelayPathSummary;
  published?: RelayPathSummary;
  serving_path?: RelayPathSummary;
  can_publish?: boolean;
  credential_pending?: boolean;
  listen_state?: string;
  dial_state?: string;
  public_state?: RelayPublicProbe['state'];
};
type RelayOption = { value: string; label: string };
export interface RelayList {
  items: RelaySummary[];
  total: number;
  counts: { all: number; available: number; pending: number; attention: number };
  entries: RelayOption[];
  landings: RelayOption[];
}
export type RelayQuery = {
  landing_engine?: string;
  service?: string;
  entry_engine?: string;
  entry_node?: string;
  landing?: string;
  status?: 'available' | 'pending' | 'attention';
  sort?: 'name' | 'attention';
  q?: string;
  pageIndex: number;
  pageSize: number;
};
export const listRelays = (query: RelayQuery, signal: AbortSignal) =>
  apiRequest<RelayList>('/relays', { query, signal });

// Used only for explicit selectors or engine-scoped operations requiring
// every managed ID. Cards and service inspectors read one page at a time.
export function listAllRelays(
  engine: string | undefined,
  service: string | undefined,
  signal: AbortSignal,
  entry?: string,
) {
  return readAllPages(
    50,
    (pageIndex, pageSize) =>
      listRelays(
        { landing_engine: engine, service, entry_engine: entry, pageIndex, pageSize },
        signal,
      ),
    (route) => route.id,
  );
}
export const getRelay = (id: string, signal: AbortSignal) =>
  apiRequest<RelayRoute>(`/relays/${id}`, { signal });
export const listRelayLandings = (
  pageIndex: number,
  q: string,
  signal: AbortSignal,
  pageSize = 20,
) =>
  apiRequest<{
    items: (SubscriptionService & { protocol: PresetConfig['protocol'] })[];
    total: number;
  }>('/relay-landings', {
    query: { pageIndex, pageSize, q },
    signal,
  });
export const getLanding = (engine: string, service: string, signal: AbortSignal) =>
  apiRequest<RelayPath>(`/engines/${engine}/services/${service}/relay-landing`, { signal });
export async function getRelayEntries(signal: AbortSignal) {
  return readAllPages(
    50,
    (pageIndex, pageSize) =>
      apiRequest<{ items: RelayEntry[]; total: number }>('/relay-entries', {
        query: { pageIndex, pageSize },
        signal,
      }),
    (v) => v.id,
  );
}
export const saveRelay = (id: string | undefined, edit: RelayEdit, session: Session) =>
  apiRequest<RelayRoute>(id ? `/relays/${id}` : '/relays', {
    method: id ? 'PUT' : 'POST',
    json: edit,
    csrfToken: session.csrf_token,
  });
export const submitRelay = (
  ...[r, op, key, session]:
    | [route: RelayRoute, operation: 'publish' | 'probe', key: string, session: Session]
    | [route: RelaySummary, operation: 'withdraw', key: string, session: Session]
) =>
  apiRequest<{ id: string }>(`/relays/${r.id}/${op}`, {
    method: 'POST',
    json: {
      version: op === 'probe' ? r.target_revision : r.draft.version,
      request_key: key,
      review: op === 'publish' ? r.publish_base : undefined,
    },
    csrfToken: session.csrf_token,
  });
export const confirmRelayCredentials = (
  id: string,
  review: RelayCredentialReview,
  session: Session,
) =>
  apiRequest<RelayRoute>(`/relays/${id}/confirm-credentials`, {
    method: 'POST',
    json: review,
    csrfToken: session.csrf_token,
  });
export const retestPublic = (route: RelayRoute, check: RelayPublicProbe, session: Session) =>
  apiRequest<RelayPublicProbe>(`/relays/${route.id}/public-probe`, {
    method: 'POST',
    json: { revision: route.target_revision, check_id: check.id },
    csrfToken: session.csrf_token,
  });
export const deleteRelay = (r: RelaySummary, session: Session) =>
  apiRequest(`/relays/${r.id}`, {
    method: 'DELETE',
    json: { version: r.draft.version },
    csrfToken: session.csrf_token,
    responseType: 'void',
  });

export function hasPublishedRelayLanding(engine: EngineRecord, serviceId: string) {
  return (
    engine.status === 'running' &&
    engine.run_intent === 'running' &&
    !engine.sync_error &&
    engine.published_revision > 0 &&
    engine.observed_revision >= engine.published_revision &&
    !!engine.published_draft?.services.some(
      (s) => s.id === serviceId && s.enabled && !s.pending_delete && s.public_host && s.public_port,
    )
  );
}

export function relayTargetsPreviousLanding(route: RelaySummary) {
  const path = route.serving_path ?? route.published;
  return Boolean(
    path &&
      (path.landing_engine_id !== route.draft.landing_engine_id ||
        path.landing_service_id !== route.draft.landing_service_id),
  );
}
