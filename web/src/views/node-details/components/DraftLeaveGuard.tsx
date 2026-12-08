import { useLayoutEffect, useRef } from 'react';
import { useBeforeUnload, useBlocker } from 'react-router';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';

export default function DraftLeaveGuard({
  dirty = true,
  onDiscard,
}: {
  dirty?: boolean;
  onDiscard: () => void;
}) {
  // React Router registers blockers in an effect. Its existing callback must see the first edit.
  const dirtyRef = useRef(dirty);
  useLayoutEffect(() => {
    dirtyRef.current = dirty;
  }, [dirty]);
  const blocker = useBlocker(({ currentLocation, nextLocation }) => {
    if (!dirtyRef.current) return false;
    const current = new URLSearchParams(currentLocation.search);
    const next = new URLSearchParams(nextLocation.search);
    return (
      currentLocation.pathname !== nextLocation.pathname ||
      current.get('tab') !== next.get('tab') ||
      current.get('engine') !== next.get('engine')
    );
  });
  useBeforeUnload((event) => {
    if (!dirtyRef.current) return;
    event.preventDefault();
    event.returnValue = '';
  });
  if (blocker.state !== 'blocked') return null;
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) blocker.reset();
      }}
    >
      <DialogContent
        title="放弃未保存的修改？"
        description="离开后将丢弃本次草稿修改。"
        footer={
          <>
            <Button variant="secondary" onClick={() => blocker.reset()}>
              继续编辑
            </Button>
            <Button
              variant="danger"
              onClick={() => {
                blocker.proceed();
                onDiscard();
              }}
            >
              放弃修改并离开
            </Button>
          </>
        }
      />
    </Dialog>
  );
}
