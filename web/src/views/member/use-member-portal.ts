import { useCallback, useEffect, useRef, useState } from 'react';
import { ApiError } from '@/api/client';
import { getMemberPortal, type MemberPortal } from '@/api/members';
import { useToastFeedback } from '@/hooks/use-toast-feedback';

export function useMemberPortal(token: string | undefined) {
  const [data, setData] = useState<MemberPortal>();
  const [loading, setLoading] = useState(Boolean(token));
  const [invalidLink, setInvalidLink] = useState(!token);
  const [failed, setFailed] = useState(false);
  const active = useRef<AbortController | null>(null);
  const [, reportError] = useToastFeedback('error');

  const invalidate = useCallback(() => {
    active.current?.abort();
    active.current = null;
    setData(undefined);
    setLoading(false);
    setInvalidLink(true);
    setFailed(false);
    reportError('');
  }, [reportError]);

  const refresh = useCallback(async () => {
    if (!token) return;
    active.current?.abort();
    const controller = new AbortController();
    active.current = controller;
    setLoading(true);
    setFailed(false);
    reportError('');
    try {
      const result = await getMemberPortal(token, controller.signal);
      if (!controller.signal.aborted) {
        setData(result);
        setInvalidLink(false);
        setFailed(false);
      }
    } catch (e) {
      if (controller.signal.aborted) return;
      if (e instanceof ApiError && (e.status === 404 || e.status === 403 || e.status === 401)) {
        invalidate();
      } else {
        setFailed(true);
        reportError('无法读取订阅状态，请检查网络后刷新状态。');
      }
    } finally {
      if (!controller.signal.aborted) {
        active.current = null;
        setLoading(false);
      }
    }
  }, [invalidate, reportError, token]);

  useEffect(() => {
    void refresh();
    return () => active.current?.abort();
  }, [refresh]);

  return { data, invalidLink, failed, loading, refresh, invalidate };
}
