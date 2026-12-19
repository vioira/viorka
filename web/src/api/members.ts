import type { Session } from './auth';
import { ApiError, apiRequest } from './client';
import type {
  ServiceConnectivity,
  ServiceRef,
  SubscriptionFetchSummary,
  SubscriptionFormat,
  SubscriptionService,
} from './subscriptions';

export type MemberCategory = 'healthy' | 'attention' | 'quota' | 'inactive';

export type MemberTagTone = 'neutral' | 'success' | 'info' | 'warning' | 'danger';

export interface MemberTag {
  id: string;
  name: string;
  tone: MemberTagTone;
  member_count?: number;
  created_at?: string;
}

export interface MemberTagList {
  items: MemberTag[];
}

export interface MemberTagEdit {
  name: string;
  tone: MemberTagTone;
}

export interface MemberTagFilter {
  tagIds?: string[];
  tagMode?: 'any' | 'all';
  untagged?: boolean;
}

export interface MemberBatchTagsRequest {
  member_ids: string[];
  add_tag_ids?: string[];
  remove_tag_ids?: string[];
}

export interface MemberBatchTagsResponse {
  updated_count: number;
}

export interface MemberCounts {
  all: number;
  healthy: number;
  attention: number;
  quota: number;
  inactive: number;
}

export interface MemberGrantView extends SubscriptionService {
  observed_version?: number;
  used_bytes: number;
}

export interface MemberSubscriptionView {
  owner_retired?: boolean;
  id: string;
  name: string;
  revoked: boolean;
  mihomo_port: number;
  version: number;
  rule_ids: string[];
  created_at: string;
  updated_at: string;
  last_access?: SubscriptionFetchSummary;
  services: MemberGrantView[];
}

export interface MemberRelaySummary extends ServiceConnectivity {
  connection_engine_id?: string;
  id: string;
  name: string;
  node_name?: string;
  node_country_code?: string;
  public_host: string;
  public_port: number;
  landing_name?: string;
  landing_node_name?: string;
  landing_country_code?: string;
  protocol?: string;
  incompatible_formats?: SubscriptionFormat[];
  sing_box_min_version?: string;
  meter_sampled_at?: string;
  status?: string;
  reason?: string;
}

export interface MemberSummary {
  id: string;
  username: string;
  email: string;
  disabled: boolean;
  created_at: string;
  version: number;
  category: MemberCategory;
  relay_quota: UserQuota;
  subscription_quota: UserQuota;
  relay_count: number;
  has_subscription: boolean;
  subscription_id?: string;
  subscription_revoked?: boolean;
  service_total: number;
  service_available: number;
  service_pending: number;
  service_attention: number;
  last_access?: SubscriptionFetchSummary;
  tags: MemberTag[];
}

export interface MemberList {
  items: MemberSummary[];
  counts: MemberCounts;
  total: number;
}

export interface MemberDetail {
  id: string;
  username: string;
  email: string;
  disabled: boolean;
  created_at: string;
  version: number;
  category: MemberCategory;
  relay_quota: UserQuota;
  subscription_quota: UserQuota;
  relay_route_ids: string[];
  relay_routes: MemberRelaySummary[];
  subscription?: MemberSubscriptionView;
  tags: MemberTag[];
}

export interface MemberOnboardSubscription {
  activate: boolean;
  name?: string;
  mihomo_port?: number;
  rule_ids?: string[];
  services?: ServiceRef[];
}

export interface MemberOnboardRequest {
  username: string;
  email?: string;
  relay_quota: QuotaPolicy;
  subscription_quota: QuotaPolicy;
  relay_route_ids?: string[];
  tag_ids?: string[];
  subscription?: MemberOnboardSubscription;
}

export interface MemberOnboardResponse {
  member: MemberDetail;
  url?: string;
  format_urls?: Partial<Record<SubscriptionFormat, string>>;
}

export interface MemberActivateSubscriptionRequest {
  name?: string;
  mihomo_port?: number;
  rule_ids?: string[];
  services?: ServiceRef[];
}

export interface MemberLockdownResponse {
  member: MemberDetail;
  url: string;
  format_urls: Partial<Record<SubscriptionFormat, string>>;
  rotated_count: number;
}

export const listMembers = (
  query: string,
  status: MemberCategory | 'all',
  pageIndex: number,
  pageSize: number,
  signal: AbortSignal,
  tagFilter?: MemberTagFilter,
) => {
  const tagIds = tagFilter?.tagIds?.filter(Boolean) ?? [];
  return apiRequest<MemberList>('/members', {
    query: {
      ...(query ? { q: query } : {}),
      ...(status !== 'all' ? { status } : {}),
      ...(tagFilter?.untagged
        ? { untagged: 'true' }
        : tagIds.length > 0
          ? {
              tags: tagIds.join(','),
              ...(tagFilter?.tagMode === 'all' ? { tag_mode: 'all' } : {}),
            }
          : {}),
      pageIndex,
      pageSize,
    },
    signal,
  });
};

export const listMemberTags = (signal?: AbortSignal) =>
  apiRequest<MemberTagList>('/member-tags', { signal });

export const createMemberTag = (session: Session, input: MemberTagEdit) =>
  apiRequest<MemberTag>('/member-tags', {
    method: 'POST',
    csrfToken: session.csrf_token,
    json: input,
  });

export const updateMemberTag = (session: Session, id: string, input: MemberTagEdit) =>
  apiRequest<MemberTag>(`/member-tags/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    csrfToken: session.csrf_token,
    json: input,
  });

export const deleteMemberTag = (session: Session, id: string) =>
  apiRequest(`/member-tags/${encodeURIComponent(id)}`, {
    method: 'DELETE',
    csrfToken: session.csrf_token,
    responseType: 'void',
  });

export const setMemberTags = (session: Session, id: string, tagIds: string[]) =>
  apiRequest<MemberDetail>(`/members/${encodeURIComponent(id)}/tags`, {
    method: 'PUT',
    csrfToken: session.csrf_token,
    json: { tag_ids: tagIds },
  });

export const batchUpdateMemberTags = (session: Session, input: MemberBatchTagsRequest) =>
  apiRequest<MemberBatchTagsResponse>('/members/batch-tags', {
    method: 'POST',
    csrfToken: session.csrf_token,
    json: input,
  });

export const getMember = (id: string, signal?: AbortSignal) =>
  apiRequest<MemberDetail>(`/members/${encodeURIComponent(id)}`, { signal });

export const onboardMember = (session: Session, input: MemberOnboardRequest) =>
  apiRequest<MemberOnboardResponse>('/members', {
    method: 'POST',
    csrfToken: session.csrf_token,
    json: input,
  });

export const setMemberStatus = (session: Session, id: string, version: number, disabled: boolean) =>
  apiRequest<MemberDetail>(`/members/${encodeURIComponent(id)}/status`, {
    method: 'PUT',
    csrfToken: session.csrf_token,
    json: { version, disabled },
  });

export const activateMemberSubscription = (
  session: Session,
  id: string,
  input: MemberActivateSubscriptionRequest = {},
) =>
  apiRequest<MemberOnboardResponse>(`/members/${encodeURIComponent(id)}/subscription`, {
    method: 'POST',
    csrfToken: session.csrf_token,
    json: input,
  });

export const claimRestoredMemberSubscription = (session: Session, id: string, version: number) =>
  apiRequest<MemberDetail>(`/members/${encodeURIComponent(id)}/subscription/claim-restored`, {
    method: 'POST',
    csrfToken: session.csrf_token,
    json: { version },
  });

export const lockdownMemberSubscription = (session: Session, id: string, version: number) =>
  apiRequest<MemberLockdownResponse>(`/members/${encodeURIComponent(id)}/subscription/lockdown`, {
    method: 'POST',
    csrfToken: session.csrf_token,
    json: { version },
  });

export const addMemberGrant = (session: Session, id: string, ref: ServiceRef) =>
  apiRequest<MemberDetail>(`/members/${encodeURIComponent(id)}/grants`, {
    method: 'POST',
    csrfToken: session.csrf_token,
    json: ref,
  });

function readGrantLink(value: unknown) {
  const url = (value as { url?: unknown } | null)?.url;
  if (typeof url !== 'string' || !/^[a-z][a-z0-9+.-]*:\/\/\S+$/i.test(url)) {
    throw new ApiError('代理链接格式无效，请刷新服务状态后重试。', 'invalid-response');
  }
  return { url };
}

export const getMemberGrantLink = (
  session: Session,
  memberId: string,
  engineId: string,
  serviceId: string,
  signal: AbortSignal,
) =>
  apiRequest<unknown>(
    `/members/${encodeURIComponent(memberId)}/grants/${encodeURIComponent(engineId)}/${encodeURIComponent(serviceId)}/connection`,
    { method: 'POST', csrfToken: session.csrf_token, signal },
  ).then(readGrantLink);

export const getPortalGrantLink = (
  token: string,
  engineId: string,
  serviceId: string,
  signal: AbortSignal,
) =>
  apiRequest<unknown>(
    `/subscription-links/${encodeURIComponent(token)}/grants/${encodeURIComponent(engineId)}/${encodeURIComponent(serviceId)}/connection`,
    { signal },
  ).then(readGrantLink);

export const removeMemberGrant = (
  session: Session,
  id: string,
  engineId: string,
  serviceId: string,
) =>
  apiRequest<MemberDetail>(
    `/members/${encodeURIComponent(id)}/grants/${encodeURIComponent(engineId)}/${encodeURIComponent(serviceId)}`,
    {
      method: 'DELETE',
      csrfToken: session.csrf_token,
    },
  );

export interface MemberAccessLog {
  id: number;
  at: string;
  user_agent: string;
  rule_id: string;
  format: string;
  result: string;
}

export interface MemberSubscriptionEdit {
  name: string;
  rule_ids: string[];
  services: ServiceRef[];
  mihomo_port: number;
  version: number;
}

export type MemberSubscriptionLink = {
  name: string;
  url: string;
  format_urls: Partial<Record<SubscriptionFormat, string>>;
};

export const listMemberServiceCandidates = (
  pageIndex: number,
  q: string,
  signal: AbortSignal,
  pageSize = 20,
) =>
  apiRequest<{ items: SubscriptionService[]; total: number }>('/members/service-candidates', {
    query: { pageIndex, pageSize, q },
    signal,
  });

export const updateMemberSubscription = (
  session: Session,
  id: string,
  edit: MemberSubscriptionEdit,
) =>
  apiRequest<MemberDetail>(`/members/${encodeURIComponent(id)}/subscription`, {
    method: 'PUT',
    csrfToken: session.csrf_token,
    json: edit,
  });

export const getMemberSubscriptionLink = (id: string, signal: AbortSignal) =>
  apiRequest<MemberOnboardResponse>(`/members/${encodeURIComponent(id)}/subscription/link`, {
    signal,
  });

export const changeMemberSubscriptionLink = (
  session: Session,
  id: string,
  version: number,
  action: 'rotate' | 'revoke',
) =>
  apiRequest<MemberOnboardResponse>(`/members/${encodeURIComponent(id)}/subscription/${action}`, {
    method: 'POST',
    csrfToken: session.csrf_token,
    json: { version },
  });

export const listMemberSubscriptionAccess = (id: string, signal: AbortSignal) =>
  apiRequest<{ items: MemberAccessLog[] }>(
    `/members/${encodeURIComponent(id)}/subscription/access`,
    {
      signal,
    },
  );

export const clearMemberSubscriptionAccess = (session: Session, id: string) =>
  apiRequest(`/members/${encodeURIComponent(id)}/subscription/access`, {
    method: 'DELETE',
    csrfToken: session.csrf_token,
    responseType: 'void',
  });

export const rotateMemberGrant = (
  session: Session,
  id: string,
  engineId: string,
  serviceId: string,
  version: number,
) =>
  apiRequest(
    `/members/${encodeURIComponent(id)}/grants/${encodeURIComponent(engineId)}/${encodeURIComponent(serviceId)}/rotate`,
    {
      method: 'POST',
      csrfToken: session.csrf_token,
      json: { version },
      responseType: 'void',
    },
  );

export interface QuotaPolicy {
  limit_bytes: number;
  reset_day: number;
  expires_at: string;
}

export interface UserQuota extends QuotaPolicy {
  used_bytes: number;
  status: 'active' | 'exhausted' | 'expired';
}

export interface AllocationEdit {
  relay_quota: QuotaPolicy;
  subscription_quota: QuotaPolicy;
  relay_route_ids: string[];
}

export interface MemberPortalService extends ServiceConnectivity {
  entry_type?: 'direct' | 'relay';
  landing_name?: string;
  id: string;
  engine_id: string;
  name: string;
  node_name: string;
  node_country_code?: string;
  engine?: string;
  protocol?: string;
  public_host?: string;
  public_port?: number;
  used_bytes?: number;
  incompatible_formats?: SubscriptionFormat[];
  sing_box_min_version?: string;
  shared_users?: boolean;
  grant_version?: number;
  status: string;
  reason?: string;
  meter_sampled_at?: string;
}

export interface MemberAllocation {
  version: number;
  relay_quota: UserQuota;
  subscription_quota: UserQuota;
  relay_route_ids: string[];
  relay_routes: MemberRelaySummary[];
  subscription?: {
    id: string;
    name: string;
    revoked?: boolean;
    url?: string;
    format_urls?: Partial<Record<SubscriptionFormat, string>>;
    last_access?: SubscriptionFetchSummary;
    services: MemberPortalService[];
  };
}

export interface MemberPortal extends MemberAllocation {
  username: string;
  server_time?: string;
}

export const saveMemberAllocation = (
  session: Session,
  id: string,
  edit: AllocationEdit & { version: number },
) =>
  apiRequest<MemberAllocation>(`/members/${encodeURIComponent(id)}/allocation`, {
    method: 'PUT',
    csrfToken: session.csrf_token,
    json: edit,
  });

export const getMemberPortal = (token: string, signal: AbortSignal) =>
  apiRequest<MemberPortal>(`/subscription-links/${encodeURIComponent(token)}/portal`, {
    signal,
  });

export const updateMemberProfile = (
  session: Session,
  id: string,
  profile: { username: string; email: string; version: number },
) =>
  apiRequest<MemberDetail>(`/members/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    csrfToken: session.csrf_token,
    json: profile,
  });
export const deleteDisabledMember = (session: Session, id: string, version: number) =>
  apiRequest(`/members/${encodeURIComponent(id)}`, {
    method: 'DELETE',
    csrfToken: session.csrf_token,
    json: { version },
    responseType: 'void',
  });
