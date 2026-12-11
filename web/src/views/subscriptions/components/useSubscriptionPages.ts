import { useEffect } from 'react';
import type { Page } from '@/api/pagination';
import { usePageList } from '@/hooks/use-page-list';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
export function useSubscriptionPages<T>(
  request: (index: number, signal: AbortSignal, size: number) => Promise<Page<T>>,
  errorID: string,
  errorTitle: string,
) {
  const list = usePageList({
    enabled: true,
    debounceMs: 180,
    fetchPage: request,
    defaultPageSize: 20,
    errorMessage: errorTitle,
  });
  const [, report] = useToastFeedback('error', errorID);
  useEffect(() => {
    report(list.error);
  }, [list.error, report]);
  return {
    items: list.loaded ? list.items : null,
    loading: list.loading,
    load: list.refresh,
    total: list.total,
    paging: {
      page: list.page,
      pageSize: list.pageSize,
      onPageChange: list.goToPage,
      onPageSizeChange: list.changePageSize,
    },
  };
}
