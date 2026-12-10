import { useCallback, useMemo } from 'react';
import { useLocation, useSearchParams } from 'react-router';
import { type Cursor, firstCursor } from './cursor-page';
import { patchQuery } from './use-query-choice';

export function restoreCursor(
  after: string,
  pageSize: number,
  saved?: Partial<Cursor> & { pageSize?: number },
): Cursor {
  if (!after) return firstCursor;
  if (
    saved?.after === after &&
    saved.pageSize === pageSize &&
    Array.isArray(saved.history) &&
    saved.history.every((entry) => typeof entry === 'string')
  ) {
    return { after, history: saved.history };
  }
  return { after, history: [] };
}

export function useUrlCursor(defaultPageSize: number, pageSizes: readonly number[]) {
  const [params, setParams] = useSearchParams();
  const { state } = useLocation();
  const size = Number(params.get('size'));
  const pageSize = pageSizes.includes(size) ? size : defaultPageSize;
  const after = params.get('after') ?? '';
  const saved = state?.cursorPage;
  const cursor = useMemo(() => restoreCursor(after, pageSize, saved), [after, pageSize, saved]);
  const write = useCallback(
    (target: Cursor, targetSize = pageSize, patch: Record<string, string | null> = {}) => {
      const next = patchQuery(params, {
        ...patch,
        after: target.after,
        size: targetSize === defaultPageSize ? null : String(targetSize),
      });
      if (
        next.toString() === params.toString() &&
        target.history.length === cursor.history.length &&
        target.history.every((entry, i) => entry === cursor.history[i])
      )
        return;
      setParams(next, {
        replace: true,
        preventScrollReset: true,
        state: { ...state, cursorPage: { ...target, pageSize: targetSize } },
      });
    },
    [cursor, defaultPageSize, pageSize, params, setParams, state],
  );
  return useMemo(() => ({ cursor, pageSize, write }), [cursor, pageSize, write]);
}

export type UrlCursor = ReturnType<typeof useUrlCursor>;
