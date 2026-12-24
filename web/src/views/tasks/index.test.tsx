import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter, Outlet, Route, Routes } from 'react-router';
import { expect, it } from 'vitest';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import { RealtimeProvider } from '@/hooks/realtime';
import { SessionSnapshotsProvider } from '@/hooks/session-snapshots-context';
import TasksPage from './index';

function renderTasks(query: string, role = 'admin') {
  return renderToStaticMarkup(
    <MemoryRouter initialEntries={[`/operations/tasks${query}`]}>
      <ToastStackProvider>
        <RealtimeProvider enabled={true} csrf="test">
          <SessionSnapshotsProvider>
            <Routes>
              <Route element={<Outlet context={{ user: { role } }} />}>
                <Route path="/operations/tasks" element={<TasksPage />} />
              </Route>
            </Routes>
          </SessionSnapshotsProvider>
        </RealtimeProvider>
      </ToastStackProvider>
    </MemoryRouter>,
  );
}

it('uses one search field for a task ID and offers only the relevant clear action', () => {
  const html = renderTasks('?q=task_Ab-01');
  expect(html.match(/<input\b/g)).toHaveLength(1);
  expect(html).toContain('type="search"');
  expect(html).toContain('value="task_Ab-01"');
  expect(html).toContain('aria-label="清除搜索"');
  expect(html).not.toContain('aria-label="清除筛选"');
  expect(html).toContain('清理设置');
  expect(html).toContain('aria-label="刷新任务"');
});

it('separates relay history from ordinary engine inspections', () => {
  expect(renderTasks('?op=relay.probe')).toContain('中转线路探测');
  expect(renderTasks('?op=engine.inspect')).toContain('检查引擎');
});

it('retains filter controls and refresh for viewers without exposing cleanup settings', () => {
  const html = renderTasks('?state=failed&node=n1&op=node.inspect&window=30d', 'viewer');
  expect(html).toContain('aria-label="清除筛选"');
  expect(html).toContain('节点 n1');
  expect(html).toContain('检查节点');
  expect(html).toContain('近 30 天');
  expect(html).not.toContain('清理设置');
  expect(html).toContain('aria-label="刷新任务"');
});
