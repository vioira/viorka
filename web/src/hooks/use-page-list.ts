import { useCallback, useEffect, useRef, useState } from 'react';
import type { Page } from '@/api/pagination';
import type { UrlPage } from './use-url-page';

type Request = { pageIndex: number; pageSize: number };
type Result<T> = Request & Page<T>;
export function usePageList<T>({
  enabled,
  fetchPage,
  defaultPageSize,
  errorMessage,
  urlPage,
  debounceMs = 0,
}: {
  enabled: boolean;
  fetchPage: (index: number, signal: AbortSignal, size: number) => Promise<Page<T>>;
  defaultPageSize: number;
  errorMessage: string;
  urlPage?: UrlPage;
  debounceMs?: number;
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
  const routeIndex = urlPage?.pageIndex ?? 1;
  const routeSize = urlPage?.pageSize ?? defaultPageSize;
  const pageIndex = result?.pageIndex ?? routeIndex;
  const pageSize = result?.pageSize ?? routeSize;
  const total = result?.total ?? 0;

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
        const page = await fetchPage(request.pageIndex, controller.signal, request.pageSize);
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
    [fetchPage, errorMessage],
  );

  const refresh = useCallback(
    async (fromFirst = false) => {
      const request = urlPage
        ? { pageIndex: routeIndex, pageSize: routeSize }
        : (committed.current ?? { pageIndex: 1, pageSize: defaultPageSize });
      if (fromFirst && urlPage && routeIndex > 1) {
        if (!live.current) return false;
        // A URL change starts the read below. Return that read's result to the mutation caller.
        return new Promise<boolean>((resolve) => {
          resetCompletion.current?.(false);
          resetCompletion.current = resolve;
          urlPage.write(1);
        });
      }
      return load({ ...request, pageIndex: fromFirst ? 1 : request.pageIndex });
    },
    [defaultPageSize, load, routeIndex, routeSize, urlPage],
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
    const start = () => {
      const pending = load({ pageIndex: routeIndex, pageSize: size });
      if (finishReset) void pending.then((ok) => finishReset(ok && routeIndex === 1));
    };
    let timer: ReturnType<typeof setTimeout> | undefined;
    if (debounceMs) {
      setResult(undefined);
      setLoading(true);
      timer = setTimeout(start, debounceMs);
    } else start();
    return () => {
      clearTimeout(timer);
      live.current = false;
      active.current?.abort();
      active.current = null;
    };
  }, [enabled, load, routeIndex, routeSize, urlControlled, debounceMs]);

  return {
    items: result?.items ?? [],
    loaded: result !== undefined,
    loading: loading || (enabled && result === undefined && !error),
    error,
    total,
    page: pageIndex,
    hasPrevious: pageIndex > 1,
    hasNext: pageIndex * pageSize < total,
    pageSize,
    goToPage: (page: number) => {
      if (urlPage) urlPage.write(page, pageSize);
      else void load({ pageIndex: page, pageSize });
    },
    changePageSize: (size: number) => {
      if (urlPage) urlPage.write(1, size);
      else void load({ pageIndex: 1, pageSize: size });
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
