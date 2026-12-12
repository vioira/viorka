import { useCallback } from 'react';
import { listMemberServiceCandidates } from '@/api/members';
import { useScrollList } from '@/hooks/use-scroll-list';
import { serviceRefKey } from './service-meta';

export function useServiceCandidates(enabled: boolean, query: string) {
  const search = query.trim();
  const fetchPage = useCallback(
    (index: number, signal: AbortSignal, size: number) =>
      listMemberServiceCandidates(index, search, signal, size),
    [search],
  );
  return useScrollList({
    enabled,
    fetchPage,
    keyOf: serviceRefKey,
    debounceMs: 180,
    errorTitle: '未能读取可选服务',
  });
}
