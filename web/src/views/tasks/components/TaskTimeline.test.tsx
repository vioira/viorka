import { renderToStaticMarkup } from 'react-dom/server';
import { expect, it } from 'vitest';
import type { TaskRecord } from '@/api/tasks';
import { taskRows } from '@/hooks/snapshot-models';
import { taskNote } from '../task-display';
import TaskStatus from './TaskStatus';
import TaskTimeline from './TaskTimeline';

const task = {
  state: 'accepted',
  attempt: 2,
  error_code: '',
  created_at: '2026-10-31T10:20:00Z',
  updated_at: '2026-10-31T10:20:08Z',
  attempt_events: [
    { attempt: 1, state: 'dispatched', recorded_at: '2026-10-31T10:20:01Z' },
    { attempt: 2, state: 'dispatched', recorded_at: '2026-10-31T10:20:03Z' },
    { attempt: 2, state: 'accepted', recorded_at: '2026-10-31T10:20:04Z' },
  ],
} as TaskRecord;
function render(overrides: Partial<TaskRecord> = {}) {
  return renderToStaticMarkup(<TaskTimeline task={{ ...task, ...overrides }} />);
}
it.each([
  ['passed', 'timeout', '入口监听通过，上游拨号连接超时', '探测异常'],
  ['refused', 'passed', '入口监听连接被拒绝，上游拨号通过', '探测异常'],
  ['passed', undefined, '入口监听通过，上游拨号未知', '结果未知'],
  ['passed', 'passed', '入口监听通过，上游拨号通过', '已完成'],
])('explains a completed check with listen %s and dial %s', (listen, dial, note, status) => {
  const probe = { source: 'auto' as const, listen, dial, private_field: 'hidden' };
  const item = { ...task, state: 'succeeded', operation: 'engine.inspect', relay_probe: probe };
  const row = taskRows({ items: [item], total: 1 }).items[0];
  expect(row.relay_probe).not.toHaveProperty('private_field');
  expect(taskNote(row)).toBe(note);
  expect(
    renderToStaticMarkup(
      <TaskStatus state={row.state} errorCode="" relayProbe={row.relay_probe} />,
    ),
  ).toContain(status);
  const timeline = render(item);
  expect(timeline).toContain(note);
  if (status !== '已完成') expect(timeline).not.toContain('确认成功');
});
it('shows real attempt timestamps, leaving unreported transitions out', () => {
  const pending = render();
  expect(pending).toContain('创建任务并入队');
  expect(pending).toContain('已派发（第 1 次）');
  expect(pending).toContain('Agent 已接收（第 2 次）');
  expect(pending).not.toContain('Agent 已接收（第 1 次）');
  expect(pending).not.toContain('开始执行');
  expect(pending).not.toContain('确认成功');
  expect(pending).toContain('尚未结束');
  const finished = render({ state: 'succeeded' });
  expect(finished).toContain('确认成功');
  expect(finished).toContain('8.0 秒');
  expect(finished.match(/<time /g)).toHaveLength(5);
});
it('keeps legacy gaps and unknown outcomes distinct from an execution failure', () => {
  const legacy = render({
    state: 'failed',
    error_code: 'engine_result_unknown',
    attempt_events: undefined,
  });
  expect(legacy).toContain('部分派发时间未记录');
  expect(legacy).toContain('结果未知');
  expect(legacy).not.toContain('已接收');
  expect(legacy.match(/<time /g)).toHaveLength(2);
  const cancelled = render({ state: 'cancelled', attempt: 0, attempt_events: undefined });
  expect(cancelled).toContain('已取消');
  expect(cancelled).not.toContain('部分派发时间未记录');
});
