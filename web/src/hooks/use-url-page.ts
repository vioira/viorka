import { useCallback, useMemo } from 'react';
import { useSearchParams } from 'react-router';
import { pageSizes } from '@/components/pagination/pages';
import { patchQuery } from './use-query-choice';

export function useUrlPage(defaultSize: number, maximum = 100) {
  const [params, setParams] = useSearchParams();
  const raw = Number(params.get('pageIndex'));
  const pageIndex = Number.isSafeInteger(raw) && raw > 0 ? raw : 1;
  const size = Number(params.get('pageSize'));
  const pageSize = pageSizes.includes(size) && size <= maximum ? size : defaultSize;
  const write = useCallback(
    (index: number, size = pageSize, patch: Record<string, string | null> = {}) => {
      const next = patchQuery(params, {
        ...patch,
        pageIndex: index === 1 ? null : String(index),
        pageSize: size === defaultSize ? null : String(size),
        after: null,
        size: null,
      });
      if (next.toString() !== params.toString())
        setParams(next, { replace: true, preventScrollReset: true });
    },
    [params, setParams, pageSize, defaultSize],
  );
  return useMemo(() => ({ pageIndex, pageSize, write }), [pageIndex, pageSize, write]);
}
export type UrlPage = ReturnType<typeof useUrlPage>;
