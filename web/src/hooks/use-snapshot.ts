import { useCallback, useLayoutEffect, useMemo, useState, useSyncExternalStore } from 'react';
import type { DisplayCache } from './session-snapshots';
import type { UrlPage } from './use-url-page';

export function useSnapshot<T, S>(cache: DisplayCache<T, S>, key: string | null) {
  const version = useSyncExternalStore(cache.subscribe, cache.version, cache.version);
  const access = cache.access;
  const scope = useMemo(
    () => ({ key, access, seed: key === null ? undefined : cache.read(key) }),
    [cache, key, access],
  );
  const [result, setResult] = useState<{
    scope: typeof scope;
    data: S;
    source?: T;
    version: number;
  }>();
  const accept = useCallback(
    (source: T) => {
      if (scope.key === null) return;
      const data = cache.save(scope.key, source, version);
      if (data !== undefined) setResult({ scope, data, source, version });
    },
    [cache, scope, version],
  );

  const discardSource = useCallback(() => {
    setResult((previous) => previous && { ...previous, source: undefined });
  }, []);
  if (result && result.scope !== scope) setResult(undefined);
  const match = result?.scope === scope ? result : undefined;
  const [admitted, setAdmitted] = useState(version);
  const resume = useCallback(() => setAdmitted(cache.version()), [cache]);
  return {
    data: match?.data ?? scope.seed,
    current: match?.version === version ? match.source : undefined,
    // A write preserves the current scope. Cached summaries, failed reads and
    // access resets must never reopen a detail view while it revalidates.
    invalidatedByWrite: match?.source !== undefined && match.version !== version,
    accept,
    discardSource,
    revoked: cache.denied && version !== admitted,
    resume,
    version,
    access,
  };
}

// For one-shot HTTP/WS reads. The request belongs to one key and cache
// revision, including retries and delayed refreshes from change events.
export function useSnapshotRead<T, S>(
  cache: DisplayCache<T, S>,
  key: string | null,
  read: (signal: AbortSignal) => Promise<T>,
) {
  const snapshot = useSnapshot(cache, key);
  const { accept, discardSource, version, revoked, resume } = snapshot;
  const [status, setStatus] = useState<{
    request: typeof accept;
    error: string;
    loading: boolean;
  }>();
  const [revision, setRevision] = useState(0);
  const refresh = useCallback(() => {
    resume();
    setRevision((n) => n + 1);
  }, [resume]);

  // Retire a request synchronously on navigation. Start it after the parent
  // layout installs the transport and this commit registers subscriptions.
  useLayoutEffect(() => {
    void revision;
    if (key === null || revoked) {
      setStatus({
        request: accept,
        loading: false,
        error: revoked ? '访问权限已失效，请刷新页面或重新登录。' : '',
      });
      return;
    }
    const controller = new AbortController();
    const { signal } = controller;
    setStatus({ request: accept, loading: true, error: '' });
    queueMicrotask(() => {
      if (signal.aborted || cache.version() !== version) return;
      read(signal)
        .then((value) => {
          if (signal.aborted || cache.version() !== version) return;
          accept(value);
          setStatus({ request: accept, loading: false, error: '' });
        })
        .catch((error) => {
          if (signal.aborted || cache.version() !== version) return;
          discardSource();
          setStatus({
            request: accept,
            loading: false,
            error: error instanceof Error ? error.message : '读取失败，请刷新重试。',
          });
        });
    });
    return () => controller.abort();
  }, [accept, discardSource, cache, key, read, version, revision, revoked]);

  const settled = status?.request === accept ? status : undefined;
  const error = settled?.error ?? '';
  const loading = key !== null && (settled?.loading ?? true);
  return { ...snapshot, current: error ? undefined : snapshot.current, loading, error, refresh };
}

export function useSnapshotPage<
  T extends { items: unknown[]; total: number },
  S extends { items: unknown[]; total: number },
>(
  cache: DisplayCache<T, S>,
  filters: string | null,
  { pageIndex, pageSize, write }: UrlPage,
  fetchPage: (index: number, signal: AbortSignal, size: number) => Promise<T>,
) {
  const key = filters === null ? null : JSON.stringify([filters, pageIndex, pageSize]);
  const read = useCallback(
    (signal: AbortSignal) => fetchPage(pageIndex, signal, pageSize),
    [fetchPage, pageIndex, pageSize],
  );
  const page = useSnapshotRead(cache, key, read);
  const total = page.data?.total ?? 0;
  return {
    ...page,
    loaded: !!page.data,
    total,
    page: pageIndex,
    pageSize,
    hasPrevious: pageIndex > 1,
    hasNext: pageIndex * pageSize < total,
    goToPage: (index: number) => write(index, pageSize),
    changePageSize: (size: number) => write(1, size),
  };
}
