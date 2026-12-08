import type { Session } from './auth';
import { apiRequest } from './client';
import { type Account, listUsers } from './users';

export type EngineGrant = {
  user_id: string;
  username: string;
  node_id: string;
  node_name: string;
  role: Account['role'];
  can_manage: boolean;
  can_export: boolean;
};

export function listEngineAccess(kind: 'nodes' | 'users', id: string, signal: AbortSignal) {
  return apiRequest<{ items: EngineGrant[] }>(`/${kind}/${encodeURIComponent(id)}/engine-access`, {
    signal,
  });
}
export function saveEngineAccess(
  session: Session,
  node: string,
  user: string,
  manage: boolean,
  allowExport: boolean,
) {
  return apiRequest(`/nodes/${encodeURIComponent(node)}/engine-access`, {
    method: 'PUT',
    csrfToken: session.csrf_token,
    json: { user_id: user, can_manage: manage, can_export: allowExport },
    responseType: 'void',
  });
}
export function removeEngineAccess(session: Session, node: string, user: string) {
  return apiRequest(
    `/users/${encodeURIComponent(user)}/engine-access/${encodeURIComponent(node)}`,
    { method: 'DELETE', csrfToken: session.csrf_token, responseType: 'void' },
  );
}
export async function activeTeamAccounts(signal: AbortSignal) {
  const result: Account[] = [];
  let after = '';
  for (;;) {
    const { items } = await listUsers(after, signal, 100);
    result.push(...items.filter((item) => item.status === 'active'));
    if (items.length < 100) return result;
    const next = items.at(-1)?.id;
    if (!next || next <= after) throw new Error('成员列表游标无效，请刷新重试。');
    after = next;
  }
}
export function transferSubscriptionOwnership(session: Session, user: string, recipient: string) {
  return apiRequest<{ transferred_count: number }>(
    `/users/${encodeURIComponent(user)}/subscription-ownership`,
    { method: 'POST', csrfToken: session.csrf_token, json: { recipient_id: recipient } },
  );
}
