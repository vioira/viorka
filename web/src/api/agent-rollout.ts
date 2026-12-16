import type { AgentRelease } from './agent-updates';
import { ApiError, apiRequest } from './client';

export type RolloutTarget = {
  node_id: string;
  arch: 'amd64' | 'arm64';
  target: AgentRelease;
  canary: boolean;
};
type RolloutMember = RolloutTarget & {
  task_id?: string;
  state: string;
  heartbeat_at?: string;
  telemetry_at?: string;
  error_code?: string;
};
export type RolloutRequest = {
  starts_at: string;
  ends_at: string;
  concurrency: number;
  nodes: RolloutTarget[];
};
export type Rollout = Omit<RolloutRequest, 'nodes'> & {
  id: string;
  state: 'running' | 'paused' | 'stopped' | 'completed';
  reason?: string;
  nodes: RolloutMember[];
};
export type RolloutStatus = { plan?: Rollout; candidates: RolloutTarget[] };

const date = (s: string) => typeof s === 'string' && Number.isFinite(Date.parse(s));
function validTarget(n: RolloutTarget) {
  return (
    typeof n?.node_id === 'string' &&
    /^[a-zA-Z0-9_-]{1,128}$/.test(n.node_id) &&
    (n.arch === 'amd64' || n.arch === 'arm64') &&
    typeof n.canary === 'boolean' &&
    /^v\d+\.\d+\.\d+$/.test(n.target?.version) &&
    /^[a-f0-9]{64}$/.test(n.target.sha256)
  );
}
export function parseRollout(value: unknown): RolloutStatus {
  const data = value as RolloutStatus | null;
  const plan = data?.plan;
  if (
    !Array.isArray(data?.candidates) ||
    !data.candidates.every(validTarget) ||
    (plan !== undefined &&
      (!plan?.id ||
        !['running', 'paused', 'completed', 'stopped'].includes(plan.state) ||
        !date(plan.starts_at) ||
        !date(plan.ends_at) ||
        !Number.isInteger(plan.concurrency) ||
        plan.concurrency < 1 ||
        plan.concurrency > 10 ||
        !Array.isArray(plan.nodes) ||
        plan.nodes.length === 0 ||
        plan.nodes.length > 100 ||
        !plan.nodes.every(
          (n) =>
            validTarget(n) &&
            typeof n.state === 'string' &&
            (n.task_id === undefined || typeof n.task_id === 'string') &&
            (n.heartbeat_at === undefined || date(n.heartbeat_at)) &&
            (n.telemetry_at === undefined || date(n.telemetry_at)),
        )))
  ) {
    throw new ApiError('分批升级计划格式无效，请刷新重试。', 'invalid-response');
  }
  return data;
}

const path = '/agent-rollout';
export const getAgentRollout = async (signal: AbortSignal) =>
  parseRollout(await apiRequest(path, { signal }));
export const startAgentRollout = async (request: RolloutRequest, csrfToken: string) =>
  parseRollout(await apiRequest(path, { method: 'POST', json: request, csrfToken }));
export const controlAgentRollout = async (
  id: string,
  action: 'stop' | 'resume',
  csrfToken: string,
) => parseRollout(await apiRequest(path, { method: 'PATCH', json: { id, action }, csrfToken }));
