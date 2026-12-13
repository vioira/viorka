import { useCallback, useEffect, useId } from 'react';
import { listMembers, type MemberCategory, type MemberTagFilter } from '@/api/members';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { useSessionSnapshots } from './session-snapshots-context';
import { useSnapshotRead } from './use-snapshot';
import type { UrlPage } from './use-url-page';

export function useMemberList(
  enabled: boolean,
  query: string,
  status: MemberCategory | 'all',
  tagFilter: MemberTagFilter,
  { pageIndex, pageSize }: Pick<UrlPage, 'pageIndex' | 'pageSize'>,
) {
  const search = query.trim();
  const errorId = useId();
  const { toast, dismiss } = useToastStack();
  const tags = tagFilter.untagged ? [] : (tagFilter.tagIds ?? []);
  const key = JSON.stringify([
    search,
    status,
    tags,
    tags.length ? tagFilter.tagMode : undefined,
    !!tagFilter.untagged,
    pageIndex,
    pageSize,
  ]);
  const read = useCallback(
    (signal: AbortSignal) => listMembers(search, status, pageIndex, pageSize, signal, tagFilter),
    [search, status, tagFilter, pageIndex, pageSize],
  );
  const page = useSnapshotRead(useSessionSnapshots().members, enabled ? key : null, read);
  const { error, refresh } = page;

  useEffect(() => {
    if (!enabled || !error) return;
    toast({
      id: errorId,
      type: 'error',
      title: '未能读取订阅用户',
      description: error,
      action: { label: '重新加载', onClick: refresh },
    });
    return () => dismiss(errorId);
  }, [dismiss, enabled, error, errorId, refresh, toast]);
  return page;
}
