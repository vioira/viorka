import type { Session } from './auth';
import { apiRequest } from './client';
export type Role = Session['user']['role'];
export type Account = {
  id: string;
  username: string;
  email: string;
  role: Role;
  status: 'active' | 'invited';
  expires_at?: string;
};
export interface Invitation {
  id: string;
  token: string;
  expires_at: string;
}
export const listUsers = (after = '', signal?: AbortSignal, limit = 50) =>
  apiRequest<{ items: Account[] }>('/users', { query: { limit, after }, signal });
export const inviteUser = (session: Session, username: string, email: string, role: Role) =>
  apiRequest<Invitation>('/users/invitations', {
    method: 'POST',
    csrfToken: session.csrf_token,
    json: { username, email, role },
  });
export const removeUser = (session: Session, id: string) =>
  apiRequest(`/users/${id}`, {
    method: 'DELETE',
    csrfToken: session.csrf_token,
    responseType: 'void',
  });
export const changeUserRole = (session: Session, id: string, role: Role) =>
  apiRequest(`/users/${id}/role`, {
    method: 'PUT',
    csrfToken: session.csrf_token,
    json: { role },
    responseType: 'void',
  });
export const acceptInvitation = (token: string, password: string) =>
  apiRequest('/auth/accept-invitation', {
    method: 'POST',
    json: { token, password },
    responseType: 'void',
  });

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
  subscription_ids: string[];
}

export interface UserAllocation {
  version: number;
  relay_quota: UserQuota;
  subscription_quota: UserQuota;
  relay_route_ids: string[];
  relay_routes: { id: string; name: string; public_host: string; public_port: number }[];
  subscriptions: { id: string; name: string; url?: string }[];
}

export const createMember = (
  session: Session,
  input: AllocationEdit & { username: string; password: string; email: string },
) => apiRequest<Account>('/users', { method: 'POST', csrfToken: session.csrf_token, json: input });

export const getAllocation = (id: string, signal: AbortSignal) =>
  apiRequest<UserAllocation>(`/users/${id}/allocation`, { signal });

export const saveAllocation = (
  session: Session,
  id: string,
  edit: AllocationEdit & { version: number },
) =>
  apiRequest<UserAllocation>(`/users/${id}/allocation`, {
    method: 'PUT',
    csrfToken: session.csrf_token,
    json: edit,
  });

export const getMemberAllocation = (signal: AbortSignal) =>
  apiRequest<UserAllocation>('/member', { signal });
