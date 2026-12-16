import { expect, it, vi } from 'vitest';
import {
  controlAgentRollout,
  getAgentRollout,
  parseRollout,
  type RolloutTarget,
  startAgentRollout,
} from './agent-rollout';
import { installApiTransport } from './client';
import { parseResourceChange } from './realtime';

const canary: RolloutTarget = {
  node_id: 'node-1',
  arch: 'arm64',
  canary: true,
  target: { version: 'v2.1.0', sha256: 'b'.repeat(64) },
};
const request = {
  starts_at: '2026-12-16T02:00:00Z',
  ends_at: '2026-12-16T03:00:00Z',
  concurrency: 1,
  nodes: [canary],
};
const plan = {
  ...request,
  id: 'id',
  state: 'paused',
  reason: 'update_rolled_back',
  nodes: [{ ...canary, task_id: 'task', state: 'failed', error_code: 'update_rolled_back' }],
};

it('sends the exact reviewed targets and plan ID through the browser RPC allowlist', async () => {
  const rpc = vi.fn(async () => ({ plan, candidates: [] }));
  const uninstall = installApiTransport(rpc);
  try {
    await getAgentRollout(new AbortController().signal);
    await startAgentRollout(request, 'csrf');
    await controlAgentRollout(plan.id, 'stop', 'csrf');
    expect(rpc).toHaveBeenNthCalledWith(1, 'getAgentRollout', expect.anything(), expect.anything());
    expect(rpc).toHaveBeenNthCalledWith(
      2,
      'startAgentRollout',
      expect.objectContaining({ body: request }),
      expect.anything(),
    );
    expect(rpc).toHaveBeenNthCalledWith(
      3,
      'controlAgentRollout',
      expect.objectContaining({ body: { action: 'stop', id: 'id' } }),
      expect.anything(),
    );
    expect(parseResourceChange({ kind: 'agent.rollout' }).kind).toBe('agent.rollout');
  } finally {
    uninstall();
  }
});
it('rejects invalid targets, absent lists and malformed recovery times', () => {
  for (const bad of [
    {},
    { candidates: [{ ...canary, target: { version: 'v2.0.0' } }] },
    { candidates: [], plan: { ...plan, nodes: [] } },
    { candidates: [], plan: { ...plan, nodes: [{ ...plan.nodes[0], heartbeat_at: 'unknown' }] } },
  ]) {
    expect(() => parseRollout(bad)).toThrow('分批升级计划格式无效');
  }
});
