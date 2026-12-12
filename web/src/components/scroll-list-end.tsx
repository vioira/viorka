import { useCallback } from 'react';
import { Button } from '@/components/arc/button/button';

export function observeListEnd(end: HTMLElement, loadMore: () => void) {
  let active = true;
  const observer = new IntersectionObserver(
    (entries) => {
      if (!active || !entries.some((entry) => entry.isIntersecting)) return;
      stop();
      loadMore();
    },
    { root: end.parentElement, rootMargin: '0px 0px 120px' },
  );
  function stop() {
    active = false;
    observer.disconnect();
  }
  observer.observe(end);
  return stop;
}

export type ScrollProgress = {
  loading?: boolean;
  failed?: boolean;
  loadMore?: () => void;
};

export default function ScrollListEnd({
  list,
  as: Tag = 'div',
}: {
  list: ScrollProgress;
  as?: 'div' | 'li';
}) {
  const { loadMore, loading, failed } = list;
  const observe = useCallback(
    (end: HTMLElement | null) => {
      if (end && loadMore) return observeListEnd(end, loadMore);
    },
    [loadMore],
  );
  if (loading)
    return (
      <Tag className="px-3 py-2 text-center text-(length:--text-sm) text-text-secondary">
        <span role="status">正在加载…</span>
      </Tag>
    );
  if (!loadMore) return null;
  if (failed)
    return (
      <Tag className="p-1 text-center">
        <Button type="button" variant="ghost" size="sm" onClick={loadMore}>
          重新加载
        </Button>
      </Tag>
    );
  return <Tag ref={observe} className="h-px" aria-hidden="true" />;
}
