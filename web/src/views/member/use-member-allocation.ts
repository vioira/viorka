import { useCallback, useEffect, useRef, useState } from 'react';
import { getMemberAllocation, type MemberAllocation } from '@/api/members';
import { useToastFeedback } from '@/hooks/use-toast-feedback';

export function useMemberAllocation() {
  const [data, setData] = useState<MemberAllocation>();
  const [loading, setLoading] = useState(true);
  const active = useRef<AbortController | null>(null);
  const [, reportError] = useToastFeedback('error');
  const refresh = useCallback(async () => {
    active.current?.abort();
    const controller = new AbortController();
    active.current = controller;
    setLoading(true);
    try {
      const result = await getMemberAllocation(controller.signal);
      if (!controller.signal.aborted) setData(result);
    } catch (e) {
      if (!controller.signal.aborted)
        reportError(e instanceof Error ? e.message : '无法读取用户额度，请重试。');
    } finally {
      if (!controller.signal.aborted) setLoading(false);
    }
  }, [reportError]);
  useEffect(() => {
    void refresh();
    return () => active.current?.abort();
  }, [refresh]);
  return { data, loading, refresh };
}
