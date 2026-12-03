import type { Session } from './auth';
import { apiRequest } from './client';
export type TeamRole = Exclude<Session['user']['role'], 'member'>;
export type Account = {
  id: string;
  username: string;
  email: string;
  role: TeamRole;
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
