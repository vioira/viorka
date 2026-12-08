import { useCallback, useEffect, useRef, useState } from 'react';
import { listPorts, type PortAllocationPage } from '@/api/port-allocations';
import { useToastFeedback } from '@/hooks/use-toast-feedback';

export function usePortAllocations(node: string, available: boolean) {
  const [page, setPage] = useState<PortAllocationPage | null>(null);
  const [loading, setLoading] = useState(true);
  const request = useRef<AbortController | null>(null);
  const [, report] = useToastFeedback('error', 'node-port-list');
  const load = useCallback(
    async (after = '') => {
      request.current?.abort();
      const controller = new AbortController();
      request.current = controller;
      setLoading(true);
      try {
        const next = await listPorts(node, available, after, controller.signal);
        if (!controller.signal.aborted)
          setPage((previous) =>
            after ? { ...next, items: [...(previous?.items ?? []), ...next.items] } : next,
          );
      } catch (err) {
        if (!controller.signal.aborted)
          report(err instanceof Error ? err.message : '未能读取节点端口池，请刷新重试。');
      } finally {
        if (!controller.signal.aborted) setLoading(false);
      }
    },
    [node, available, report],
  );
  useEffect(() => {
    void load();
    return () => request.current?.abort();
  }, [load]);
  return { page, loading, load };
}
