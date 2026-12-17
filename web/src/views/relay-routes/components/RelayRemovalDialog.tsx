import { useRef, useState } from 'react';
import { useOutletContext } from 'react-router';
import type { Session } from '@/api/auth';
import { deleteRelay, type RelaySummary, submitRelay } from '@/api/relays';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { relayRemovalAction } from '@/components/proxy/relay-meta';

export default function RelayRemovalDialog({
  route,
  onClose,
  onSubmitted,
  returnFocus,
}: {
  route: RelaySummary;
  onClose: () => void;
  onSubmitted: (action: 'withdraw' | 'delete') => void;
  returnFocus: () => void;
}) {
  const session = useOutletContext<Session>();
  const { toast, dismiss } = useToastStack();
  // A realtime update must never turn a withdrawal confirmation into a deletion.
  const [review] = useState(route);
  const action = relayRemovalAction(review);
  const [busy, setBusy] = useState(false);
  const requestKey = useRef('');
  const title = action === 'delete' ? '删除中转线路' : '停用并撤除规则';
  const errorId = `relay-action-${review.id}`;

  async function submit() {
    if (!action || busy) return;
    if (
      route.id !== review.id ||
      route.draft.version !== review.draft.version ||
      route.target_revision !== review.target_revision ||
      relayRemovalAction(route) !== action
    ) {
      onClose();
      toast({ id: errorId, type: 'warning', title: '线路状态已变化，请重新确认操作' });
      return;
    }
    setBusy(true);
    try {
      if (action === 'withdraw') {
        requestKey.current ||= crypto.randomUUID();
        await submitRelay(review, 'withdraw', requestKey.current, session);
      } else {
        await deleteRelay(review, session);
      }
      dismiss(errorId);
      toast({
        type: 'success',
        title: action === 'delete' ? '已删除中转线路' : '已停止分发并提交撤除任务',
      });
      onSubmitted(action);
    } catch (error) {
      if (error instanceof Error && error.name === 'AbortError') return;
      toast({
        id: errorId,
        type: 'error',
        title: action === 'delete' ? '未能删除线路' : '未能提交撤除任务',
        description: error instanceof Error ? error.message : undefined,
      });
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !busy) onClose();
      }}
    >
      <DialogContent
        title={title}
        description={review.draft.name}
        className="[&_button]:border-text-muted!"
        onCloseAutoFocus={(event) => {
          event.preventDefault();
          returnFocus();
        }}
        footer={
          <>
            <Button variant="secondary" onClick={onClose} disabled={busy}>
              取消
            </Button>
            <Button variant="danger" loading={busy} onClick={submit}>
              {title}
            </Button>
          </>
        }
      >
        <p className="text-(length:--text-sm) leading-relaxed text-text-secondary">
          {action === 'delete'
            ? '线路记录将永久删除，已有订阅中的引用会失效。重新创建同名线路后，需在订阅中重新选择。'
            : '提交后，订阅将停止分发此线路。入口节点撤除规则后，已缓存该入口的客户端也将失去转发路径。待节点确认后，可再选择「删除线路」移除记录。'}
        </p>
      </DialogContent>
    </Dialog>
  );
}
