import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router';
import { expect, it } from 'vitest';
import type { Rollout } from '@/api/agent-rollout';
import { RolloutProgress } from './AgentRollout';

const plan: Rollout = {
  id: 'rc',
  starts_at: '2026-12-16T02:00:00Z',
  ends_at: '2026-12-16T03:00:00Z',
  state: 'running',
  concurrency: 1,
  nodes: [
    {
      node_id: 'first',
      arch: 'amd64',
      canary: true,
      state: 'observing',
      task_id: 'task-id',
      heartbeat_at: '2026-12-16T02:04:10Z',
      target: { version: 'v2.3.4', sha256: 'a'.repeat(64) },
    },
  ],
};
function render(p: Rollout) {
  return renderToStaticMarkup(
    <MemoryRouter>
      <RolloutProgress plan={p} names={new Map()} now={Date.parse('2026-12-16T02:05:00Z')} />
    </MemoryRouter>,
  );
}
it('never infers recovery from the heartbeat and links to the reviewed task', () => {
  const html = render(plan);
  expect(html).toContain('首批');
  expect(html).toContain('已恢复 0 / 1');
  expect(html).toContain('遥测 等待恢复');
  expect(html).toContain('/operations/tasks?task=task-id');
});
it('shows rollback and unknown outcomes separately', () => {
  expect(render({ ...plan, state: 'paused', reason: 'update_result_unknown' })).toContain(
    '升级结果未知',
  );
  expect(render({ ...plan, state: 'paused', reason: 'update_rolled_back' })).toContain(
    '已回滚到旧版',
  );
});
