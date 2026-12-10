import { useEffect, useState } from 'react';
import {
  parseTaskPage,
  parseTaskSummary,
  type TaskPage,
  type TaskQueryFilters,
  type TaskSummary,
} from '@/api/tasks';
import { useBrowserView } from '@/hooks/use-browser-view';
import { useToastFeedback } from '@/hooks/use-toast-feedback';

const validID = /^[A-Za-z0-9_-]{1,128}$/;

export function taskFilterError(after: string, filters: TaskQueryFilters) {
  const query = filters.q ?? '';
  if (new TextEncoder().encode(query).length > 128 || /\p{Cc}/u.test(query)) {
    return '搜索内容须在 128 字节以内，且不能包含控制字符。';
  }
  if (filters.node_id && !validID.test(filters.node_id)) return '节点标识无效，请清除节点筛选。';
  if (after && !validID.test(after)) return '任务分页游标无效，请清除筛选后重试。';
  return '';
}

export function useTasks(state: string, after: string, filters: TaskQueryFilters) {
  const [revision, setRevision] = useState(0);
  const [page, setPage] = useState<TaskPage | null>(null);
  const [summary, setSummary] = useState<TaskSummary | null>(null);
  const [, report] = useToastFeedback('error', 'task-filter');
  const error = taskFilterError(after, filters);
  useEffect(() => {
    report(error);
  }, [error, report]);

  const list = useBrowserView(
    'task_page',
    error
      ? null
      : {
          state,
          after,
          ...(filters.node_id ? { node: filters.node_id } : {}),
          ...(filters.operation ? { operation: filters.operation } : {}),
          ...(filters.q ? { query: filters.q } : {}),
          ...(filters.since ? { since: filters.since } : {}),
          ...(filters.until ? { until: filters.until } : {}),
        },
    revision,
    parseTaskPage,
    setPage,
  );
  const stats = useBrowserView('task_summary', {}, revision, parseTaskSummary, setSummary);
  return {
    page,
    summary,
    loading: !error && list.loading,
    pageFailed: Boolean(error) || list.failed,
    stale: Boolean(error) || list.failed || stats.failed,
    refresh: () => setRevision((n) => n + 1),
  };
}
