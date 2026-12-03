import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { listMemberTags, type MemberTag } from '@/api/members';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';

export function useMemberTags(enabled: boolean) {
  const [tags, setTags] = useState<MemberTag[] | null>(null);
  const [loading, setLoading] = useState(enabled);
  const abortRef = useRef<AbortController | null>(null);
  const errorId = useId();
  const { toast, dismiss } = useToastStack();

  const refresh = useCallback(async () => {
    if (!enabled) return;
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    setLoading(true);
    try {
      const result = await listMemberTags(controller.signal);
      if (!controller.signal.aborted) {
        setTags(result.items);
        dismiss(errorId);
      }
    } catch (error) {
      if (!controller.signal.aborted) {
        toast({
          id: errorId,
          type: 'error',
          title: '未能读取用户标签',
          description: error instanceof Error ? error.message : '请刷新重试。',
          action: { label: '重试', onClick: () => void refresh() },
        });
      }
    } finally {
      if (!controller.signal.aborted) setLoading(false);
    }
  }, [dismiss, enabled, errorId, toast]);

  useEffect(() => {
    if (!enabled) return;
    void refresh();
    return () => abortRef.current?.abort();
  }, [enabled, refresh]);

  return { tags, setTags, loading, refresh };
}
