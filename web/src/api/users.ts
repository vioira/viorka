import type { Session } from './auth';
import { apiRequest } from './client';
export type TeamRole = Session['user']['role'];
export type Account = {
  id: string;
  username: string;
  email: string;
  role: TeamRole;
  status: 'active' | 'invited' | 'disabled';
  expires_at?: string;
};
export interface Invitation {
  id: string;
  token: string;
  expires_at: string;
}
export const listUsers = (pageIndex = 1, signal?: AbortSignal, pageSize = 50) =>
  apiRequest<{ items: Account[]; total: number }>('/users', {
    query: { pageIndex, pageSize },
    signal,
  });
export const inviteUser = (session: Session, username: string, email: string, role: TeamRole) =>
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
export const changeUserRole = (session: Session, id: string, role: TeamRole) =>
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

export const restoreUser = (session: Session, id: string) =>
  apiRequest(`/users/${encodeURIComponent(id)}/restore`, {
    method: 'POST',
    csrfToken: session.csrf_token,
    responseType: 'void',
  });
export const deleteDisabledUser = (session: Session, id: string) =>
  apiRequest(`/users/${encodeURIComponent(id)}/disabled`, {
    method: 'DELETE',
    csrfToken: session.csrf_token,
    responseType: 'void',
  });
