import { useEffect, useId, useState } from 'react';
import { ApiError } from '@/api/client';
import type { Page } from '@/api/pagination';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';

type FetchPage<T> = (index: number, signal: AbortSignal, size: number) => Promise<Page<T>>;
type Batch<T> = Page<T> & { nextPage: number | null };

export const optionId = (item: { id: string }) => item.id;

export function appendScrollPage<T>(
  previous: Batch<T> | null,
  page: Page<T>,
  size: number,
  keyOf: (item: T) => string,
): Batch<T> {
  if (previous && !previous.nextPage) return previous;
  const index = previous?.nextPage ?? 1;
  // Use the original upper bound and server offset, even if adjacent pages overlap.
  const total = Math.min(previous?.total ?? page.total, page.total);
  const items = previous ? [...previous.items] : [];
  const seen = new Set(items.map(keyOf));
  const before = items.length;
  for (const item of page.items) {
    const key = keyOf(item);
    if (seen.has(key)) continue;
    seen.add(key);
    items.push(item);
  }
  if (page.items.length && items.length === before)
    throw new ApiError('分页数据重复，请刷新重试。', 'invalid-response');
  const nextPage = page.items.length === size && index * size < total ? index + 1 : null;
  return { items, total, nextPage };
}

type ListState<T> = {
  source: FetchPage<T>;
  batch: Batch<T> | null;
  status: 'loading' | 'ready' | 'failed';
  loadMore?: () => void;
};

// A stable fetchPage identifies a search. Changing it cancels the old search and resets the list.
export function useScrollList<T>({
  fetchPage,
  keyOf,
  errorTitle,
  enabled = true,
  pageSize = 20,
  debounceMs = 0,
}: {
  fetchPage: FetchPage<T>;
  keyOf: (item: T) => string;
  errorTitle: string;
  enabled?: boolean;
  pageSize?: number;
  debounceMs?: number;
}) {
  const [state, setState] = useState<ListState<T> | null>(null);
  const { toast, dismiss } = useToastStack();
  const id = useId();
  useEffect(() => {
    setState(null);
    if (!enabled) return;
    const controller = new AbortController();
    const { signal } = controller;
    let pending = false;
    async function load(previous: Batch<T> | null) {
      if (pending || signal.aborted || (previous && !previous.nextPage)) return;
      pending = true;
      dismiss(id);
      setState({ source: fetchPage, batch: previous, status: 'loading' });
      try {
        const page = await fetchPage(previous?.nextPage ?? 1, signal, pageSize);
        if (signal.aborted) return;
        const batch = appendScrollPage(previous, page, pageSize, keyOf);
        setState({
          source: fetchPage,
          batch,
          status: 'ready',
          loadMore: batch.nextPage ? () => void load(batch) : undefined,
        });
      } catch (error) {
        if (signal.aborted) return;
        const retry = () => void load(previous);
        setState({ source: fetchPage, batch: previous, status: 'failed', loadMore: retry });
        toast({
          id,
          type: 'error',
          title: errorTitle,
          description: error instanceof Error ? error.message : '请重新加载。',
          action: { label: '重新加载', onClick: retry },
        });
      } finally {
        pending = false;
      }
    }
    const timer = debounceMs ? setTimeout(() => void load(null), debounceMs) : undefined;
    if (!debounceMs) void load(null);
    return () => {
      controller.abort();
      clearTimeout(timer);
      dismiss(id);
    };
  }, [enabled, fetchPage, pageSize, keyOf, debounceMs, errorTitle, id, toast, dismiss]);

  const current = enabled && state?.source === fetchPage ? state : null;
  return {
    items: current?.batch?.items ?? null,
    total: current?.batch?.total,
    hasMore: Boolean(current?.batch?.nextPage),
    loading: enabled && (!current || current.status === 'loading'),
    failed: current?.status === 'failed',
    loadMore: current?.loadMore,
  };
}
