import { useEffect, useState } from 'react';
import { parseTaskPage, parseTaskSummary, type TaskQueryFilters } from '@/api/tasks';
import { useSessionSnapshots } from '@/hooks/session-snapshots-context';
import { useBrowserView } from '@/hooks/use-browser-view';
import { useSnapshot } from '@/hooks/use-snapshot';
import { useToastFeedback } from '@/hooks/use-toast-feedback';

const validID = /^[A-Za-z0-9_-]{1,128}$/;
export const TASK_WINDOWS = ['all', '1h', '24h', '7d', '30d'] as const;
export type TaskWindow = (typeof TASK_WINDOWS)[number];

// Match the WS resource ID grammar and exclude the reserved /tasks/summary route.
export function isTaskID(id: string) {
  return validID.test(id) && id !== 'summary';
}

export function taskFilterError(filters: TaskQueryFilters) {
  const query = filters.q ?? '';
  if (new TextEncoder().encode(query).length > 128 || /\p{Cc}/u.test(query)) {
    return '搜索内容须在 128 字节以内，且不能包含控制字符。';
  }
  if (filters.node_id && !validID.test(filters.node_id)) return '节点标识无效，请清除节点筛选。';
  return '';
}

export function useTasks(
  state: string,
  pageIndex: number,
  pageSize: number,
  filters: TaskQueryFilters,
  windowName: TaskWindow = 'all',
) {
  const [revision, setRevision] = useState(0);
  const cache = useSessionSnapshots();
  const [, report] = useToastFeedback('error', 'task-filter');
  const error = taskFilterError(filters);
  const params = {
    state,
    pageIndex,
    pageSize,
    node: filters.node_id || undefined,
    operation: filters.operation || undefined,
    query: filters.q || undefined,
    range: windowName === 'all' ? undefined : windowName,
    since: filters.since || undefined,
    until: filters.until || undefined,
  };
  const key = JSON.stringify(params);
  const page = useSnapshot(cache.tasks, error ? null : key);
  const summary = useSnapshot(cache.summary, 'all');
  const revoked = page.revoked || summary.revoked;
  useEffect(() => {
    report(error || (revoked ? '任务访问权限已变化，请刷新任务。' : ''));
  }, [error, report, revoked]);

  const list = useBrowserView(
    'task_page',
    error || revoked ? null : params,
    `${revision}/${page.version}`,
    parseTaskPage,
    page.accept,
    true,
  );
  const stats = useBrowserView(
    'task_summary',
    revoked ? null : {},
    `${revision}/${summary.version}`,
    parseTaskSummary,
    summary.accept,
    true,
  );
  return {
    page: page.current ?? page.data ?? null,
    summary: summary.data ?? null,
    summaryStale: stats.failed || revoked,
    loading: !error && list.loading,
    pageFailed: Boolean(error) || list.failed || revoked,
    stale: Boolean(error) || list.failed || stats.failed || revoked,
    refresh: () => {
      page.resume();
      summary.resume();
      setRevision((n) => n + 1);
    },
  };
}
