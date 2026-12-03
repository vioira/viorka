import { useCallback, useEffect, useRef, useState } from 'react';
import { type Cursor, cursorForPage, firstCursor, pageWithLookahead } from './cursor-page';

// These collection endpoints accept at most 100 rows per request. Reserve one for lookahead.
export const cursorListPageSizes = [10, 20, 50];

type Request = { cursor: Cursor; pageSize: number };
type Result<T> = Request & { items: T[]; nextCursor: string };
type Fetch<T> = (after: string, signal: AbortSignal, limit: number) => Promise<T>;
type CursorSource<T> =
  | { fetchItems: Fetch<T[]>; fetchPage?: never }
  | { fetchPage: Fetch<{ items: T[]; nextCursor: string }>; fetchItems?: never };

export function useCursorList<T extends { id: string }>({
  enabled,
  fetchItems,
  fetchPage,
  defaultPageSize,
  errorMessage,
}: CursorSource<T> & {
  enabled: boolean;
  defaultPageSize: number;
  errorMessage: string;
}) {
  const [result, setResult] = useState<Result<T>>();
  const [loading, setLoading] = useState(enabled);
  const [error, setError] = useState('');
  const active = useRef<AbortController | null>(null);
  const live = useRef(false);
  const committed = useRef<Request | null>(null);
  const lastRequest = useRef<Request | null>(null);
  const cursor = result?.cursor ?? firstCursor;
  const pageSize = result?.pageSize ?? defaultPageSize;
  const nextCursor = result?.nextCursor ?? '';

  const load = useCallback(
    async (request: Request): Promise<boolean> => {
      if (!live.current) return false;
      active.current?.abort();
      const controller = new AbortController();
      active.current = controller;
      lastRequest.current = request;
      setLoading(true);
      setError('');
      try {
        const page = fetchPage
          ? await fetchPage(request.cursor.after, controller.signal, request.pageSize)
          : pageWithLookahead(
              await fetchItems(request.cursor.after, controller.signal, request.pageSize + 1),
              request.pageSize,
            );
        if (controller.signal.aborted) return false;
        committed.current = request;
        setResult({ ...request, ...page });
        return true;
      } catch (cause) {
        if (!controller.signal.aborted)
          setError(cause instanceof Error ? cause.message : errorMessage);
        return false;
      } finally {
        if (!controller.signal.aborted) {
          active.current = null;
          setLoading(false);
        }
      }
    },
    [fetchItems, fetchPage, errorMessage],
  );

  const refresh = useCallback(
    (fromFirst = false) =>
      load({
        cursor: fromFirst ? firstCursor : (committed.current?.cursor ?? firstCursor),
        pageSize: committed.current?.pageSize ?? defaultPageSize,
      }),
    [defaultPageSize, load],
  );
  const retry = useCallback(() => {
    if (lastRequest.current) void load(lastRequest.current);
  }, [load]);
  useEffect(() => {
    if (!enabled) return;
    live.current = true;
    void refresh(true);
    return () => {
      live.current = false;
      active.current?.abort();
      active.current = null;
    };
  }, [enabled, refresh]);

  return {
    items: result?.items ?? [],
    loaded: result !== undefined,
    loading: loading || (enabled && result === undefined && !error),
    error,
    page: cursor.history.length + 1,
    hasNext: !!nextCursor,
    pageSize,
    goToPage: (page: number) => {
      if (loading || active.current) return;
      const target = cursorForPage(cursor, page, nextCursor);
      if (target !== cursor) void load({ cursor: target, pageSize });
    },
    changePageSize: (size: number) => {
      if (!loading && !active.current && size !== pageSize && cursorListPageSizes.includes(size))
        void load({ cursor: firstCursor, pageSize: size });
    },
    refresh,
    retry,
    reset: () => {
      active.current?.abort();
      active.current = null;
      committed.current = null;
      lastRequest.current = null;
      setResult(undefined);
      setError('');
      setLoading(false);
    },
    updateItems: (update: (items: T[]) => T[]) =>
      setResult((value) => value && { ...value, items: update(value.items) }),
  };
}
