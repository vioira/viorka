import { useCallback, useEffect, useId, useState } from 'react';
import { listMembers, type MemberCategory, type MemberCounts } from '@/api/members';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { useCursorList } from './use-cursor-list';

export function useMemberList(enabled: boolean, query: string, status: MemberCategory | 'all') {
  const [search, setSearch] = useState(query.trim());
  const [counts, setCounts] = useState<MemberCounts>();
  const errorId = useId();
  const { toast, dismiss } = useToastStack();
  const pendingSearch = search !== query.trim();

  useEffect(() => {
    if (!pendingSearch) return;
    const timeout = window.setTimeout(() => setSearch(query.trim()), 200);
    return () => window.clearTimeout(timeout);
  }, [pendingSearch, query]);

  const fetchPage = useCallback(
    async (after: string, signal: AbortSignal, limit: number) => {
      const page = await listMembers(search, status, after, limit, signal);
      if (!signal.aborted) setCounts(page.counts);
      return { items: page.items, nextCursor: page.next_cursor };
    },
    [search, status],
  );
  const page = useCursorList({
    enabled,
    fetchPage,
    defaultPageSize: 20,
    errorMessage: '请重试读取订阅用户。',
  });
  const { error, retry } = page;

  useEffect(() => {
    if (!enabled || !error) return;
    toast({
      id: errorId,
      type: 'error',
      title: '未能读取订阅用户',
      description: error,
      action: { label: '重新加载', onClick: retry },
    });
    return () => dismiss(errorId);
  }, [dismiss, enabled, error, errorId, retry, toast]);

  return { ...page, counts, loading: page.loading || pendingSearch };
}
