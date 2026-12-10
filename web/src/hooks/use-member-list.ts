import { useCallback, useEffect, useId, useState } from 'react';
import {
  listMembers,
  type MemberCategory,
  type MemberCounts,
  type MemberTagFilter,
} from '@/api/members';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { useCursorList } from './use-cursor-list';
import type { UrlCursor } from './use-url-cursor';

export function useMemberList(
  enabled: boolean,
  query: string,
  status: MemberCategory | 'all',
  tagFilter?: MemberTagFilter,
  urlPage?: UrlCursor,
) {
  const [localQuery, setLocalQuery] = useState(query.trim());
  const search = urlPage ? query.trim() : localQuery;
  const pending = search !== query.trim();
  useEffect(() => {
    if (!pending) return;
    const timeout = window.setTimeout(() => setLocalQuery(query.trim()), 200);
    return () => window.clearTimeout(timeout);
  }, [pending, query]);
  const [counts, setCounts] = useState<MemberCounts>();
  const errorId = useId();
  const { toast, dismiss } = useToastStack();

  const untagged = tagFilter?.untagged ?? false;
  const tagMode = tagFilter?.tagMode ?? 'any';
  const tagIdsCsv = (tagFilter?.tagIds ?? []).filter(Boolean).join(',');

  const fetchPage = useCallback(
    async (after: string, signal: AbortSignal, limit: number) => {
      const parsedFilter: MemberTagFilter | undefined = untagged
        ? { untagged: true }
        : tagIdsCsv
          ? { tagIds: tagIdsCsv.split(','), tagMode }
          : undefined;
      const page = await listMembers(search, status, after, limit, signal, parsedFilter);
      if (!signal.aborted) setCounts(page.counts);
      return { items: page.items, nextCursor: page.next_cursor };
    },
    [search, status, tagIdsCsv, tagMode, untagged],
  );
  const page = useCursorList({
    enabled,
    fetchPage,
    defaultPageSize: 20,
    errorMessage: '请重试读取订阅用户。',
    urlPage,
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

  return { ...page, counts, loading: page.loading || pending };
}
