import { renderToStaticMarkup } from 'react-dom/server';
import { expect, it } from 'vitest';
import type { TaskSummary } from '@/api/tasks';
import TaskMetrics from './TaskMetrics';

const pending: TaskSummary = {
  total: 2,
  active: 2,
  failed: 0,
  succeeded: 0,
  success_rate: null,
  since: '2026-12-11T00:00:00Z',
  until: '2026-12-12T00:00:00Z',
};

function render(summary: TaskSummary | null, stale = false) {
  return renderToStaticMarkup(<TaskMetrics summary={summary} stale={stale} />);
}

it('separates loading, unavailable, unfinished, all-failed and stale statistics', () => {
  expect(render(null)).toContain('正在读取任务统计');
  expect(render(null, true)).toContain('统计尚未读取');
  expect(render(pending)).toContain('暂无已完成样本');
  const failed = { ...pending, active: 0, failed: 2, success_rate: 0 };
  expect(render(failed)).not.toContain('暂无已完成样本');
  expect(render(failed)).toContain('0.0%');
  expect(render(failed, true)).toContain('显示上次数据');
});
