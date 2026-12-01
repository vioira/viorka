import { useCallback, useEffect, useRef, useState } from 'react';
import { getAllocation, getMemberAllocation, type UserAllocation } from '@/api/users';
import { useToastFeedback } from '@/hooks/use-toast-feedback';

// null is a new allocation, undefined is the signed-in member.
export function useAllocation(id?: string | null) {
  const [data, setData] = useState<UserAllocation>();
  const [loading, setLoading] = useState(id !== null);
  const active = useRef<AbortController | null>(null);
  const [, reportError] = useToastFeedback('error');
  const refresh = useCallback(async () => {
    if (id === null) return;
    active.current?.abort();
    const controller = new AbortController();
    active.current = controller;
    setLoading(true);
    try {
      const result = await (id
        ? getAllocation(id, controller.signal)
        : getMemberAllocation(controller.signal));
      if (!controller.signal.aborted) setData(result);
    } catch (e) {
      if (!controller.signal.aborted)
        reportError(e instanceof Error ? e.message : '无法读取用户额度，请重试。');
    } finally {
      if (!controller.signal.aborted) setLoading(false);
    }
  }, [id, reportError]);
  useEffect(() => {
    void refresh();
    return () => active.current?.abort();
  }, [refresh]);
  return { data, loading, refresh };
}
