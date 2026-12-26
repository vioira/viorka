import type { Session } from './auth';
import { apiRequest } from './client';

export type AgentHeaderMode = 'off' | 'observe' | 'enforce';

export interface AgentHeaderNode {
  id: string;
  name: string;
  match: 'current' | 'secondary' | 'mismatch' | 'unseen';
  delivery: '' | 'pending' | 'applied' | 'failed' | 'stale' | 'unsupported';
  checked_at: string;
}

export interface AgentHeaderPolicy {
  revision: number;
  configured: boolean;
  mode: AgentHeaderMode;
  phase: 'stable' | 'prepared' | 'rotating';
  requests: { http: number; http_mismatch: number; wss: number; wss_mismatch: number };
  stats: {
    total: number;
    current: number;
    secondary: number;
    mismatch: number;
    unseen: number;
    unsupported: number;
    failed: number;
    attention: AgentHeaderNode[];
  };
}

export type AgentHeaderEdit =
  | { action: 'configure' | 'prepare'; value: string }
  | { action: 'mode'; mode: AgentHeaderMode }
  | { action: 'activate' | 'cancel' | 'rollback' | 'retire' };

export interface AgentHeaderSecret {
  revision: number;
  current: string;
  secondary: string;
  cloudflare_rule: string;
}

const path = '/settings/agent-user-agent';

export const getAgentHeaderPolicy = (signal?: AbortSignal) =>
  apiRequest<AgentHeaderPolicy>(path, { signal });

export const getAgentHeaderSecret = (signal?: AbortSignal) =>
  apiRequest<AgentHeaderSecret>(`${path}/secret`, { signal });

export const saveAgentHeaderPolicy = (session: Session, revision: number, edit: AgentHeaderEdit) =>
  apiRequest<AgentHeaderPolicy>(path, {
    method: 'PUT',
    csrfToken: session.csrf_token,
    json: { revision, ...edit },
  });
