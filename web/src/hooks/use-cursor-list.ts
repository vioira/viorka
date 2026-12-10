import { useCallback, useEffect, useRef, useState } from 'react';
import {
  type Cursor,
  cursorForPage,
  firstCursor,
  hasUnknownPage,
  pageWithLookahead,
} from './cursor-page';
import type { UrlCursor } from './use-url-cursor';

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
  urlPage,
}: CursorSource<T> & {
  enabled: boolean;
  defaultPageSize: number;
  errorMessage: string;
  urlPage?: UrlCursor;
}) {
  const [result, setResult] = useState<Result<T>>();
  const [loading, setLoading] = useState(enabled);
  const [error, setError] = useState('');
  const active = useRef<AbortController | null>(null);
  const live = useRef(false);
  const committed = useRef<Request | null>(null);
  const resetCompletion = useRef<((loaded: boolean) => void) | null>(null);
  const urlControlled = urlPage !== undefined;
  const lastRequest = useRef<Request | null>(null);
  const routeCursor = urlPage?.cursor ?? firstCursor;
  const routeSize = urlPage?.pageSize ?? defaultPageSize;
  const cursor = result?.cursor ?? routeCursor;
  const pageSize = result?.pageSize ?? routeSize;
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
    async (fromFirst = false) => {
      const request = urlPage
        ? { cursor: routeCursor, pageSize: routeSize }
        : (committed.current ?? { cursor: firstCursor, pageSize: defaultPageSize });
      if (fromFirst && urlPage && routeCursor.after) {
        if (!live.current) return false;
        // A URL change starts the read below. Return that read's result to the mutation caller.
        return new Promise<boolean>((resolve) => {
          resetCompletion.current?.(false);
          resetCompletion.current = resolve;
          urlPage.write(firstCursor);
        });
      }
      return load({ ...request, cursor: fromFirst ? firstCursor : request.cursor });
    },
    [defaultPageSize, load, routeCursor, routeSize, urlPage],
  );
  const retry = useCallback(() => {
    if (lastRequest.current) void load(lastRequest.current);
  }, [load]);
  useEffect(() => () => resetCompletion.current?.(false), []);
  useEffect(() => {
    const finishReset = resetCompletion.current;
    resetCompletion.current = null;
    if (!enabled) {
      finishReset?.(false);
      return;
    }
    live.current = true;
    const size = urlControlled ? routeSize : (committed.current?.pageSize ?? routeSize);
    const pending = load({ cursor: routeCursor, pageSize: size });
    if (finishReset) void pending.then((ok) => finishReset(ok && !routeCursor.after));
    return () => {
      live.current = false;
      active.current?.abort();
      active.current = null;
    };
  }, [enabled, load, routeCursor, routeSize, urlControlled]);

  return {
    items: result?.items ?? [],
    loaded: result !== undefined,
    loading: loading || (enabled && result === undefined && !error),
    error,
    page: cursor.history.length + 1,
    hasNext: !!nextCursor,
    hasPrevious: !!cursor.after,
    onFirstPage: urlPage && hasUnknownPage(cursor) ? () => urlPage.write(firstCursor) : undefined,
    pageSize,
    goToPage: (page: number) => {
      if (loading || active.current) return;
      const target = cursorForPage(cursor, page, nextCursor);
      if (target === cursor) return;
      if (urlPage) urlPage.write(target, pageSize);
      else void load({ cursor: target, pageSize });
    },
    changePageSize: (size: number) => {
      if (loading || active.current || size === pageSize || !cursorListPageSizes.includes(size))
        return;
      if (urlPage) urlPage.write(firstCursor, size);
      else void load({ cursor: firstCursor, pageSize: size });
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
