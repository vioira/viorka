import { Check, type LucideIcon, Settings2 } from 'lucide-react';
import { type FormEvent, type ReactNode, useId, useRef, useState } from 'react';
import { ApiError } from '@/api/client';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogClose, DialogContent, DialogTrigger } from '@/components/arc/dialog/dialog';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { Tooltip } from '@/components/arc/tooltip/tooltip';
import { RelayImpactReview, type ReviewTarget, useRelayReview } from './RelayImpactReview';
export default function EngineOperation({
  reviewTarget,
  title,
  children,
  description,
  inline = false,
  onBusyChange,
  disabled,
  disabledReason,
  run,
  onDone,
  open: controlledOpen,
  onOpenChange,
  returnFocus,
  variant = 'secondary',
  confirmDisabled = false,
  onRejected,
  confirmVariant = 'primary',
  icon: Icon = Settings2,
}: {
  reviewTarget?: ReviewTarget;
  children?: (locked: boolean) => ReactNode;
  returnFocus?: () => void;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  variant?: 'primary' | 'secondary';
  confirmDisabled?: boolean;
  onRejected?: () => void;
  confirmVariant?: 'primary' | 'danger';
  title: string;
  icon?: LucideIcon;
  description?: string;
  inline?: boolean;
  onBusyChange?: (busy: boolean) => void;
  disabled: boolean;
  disabledReason?: string;
  run: (key: string, snapshot?: string) => Promise<{ id?: string; local_only?: boolean }>;
  onDone: () => Promise<void>;
}) {
  const { toast, dismiss } = useToastStack();
  const errorId = `engine-${title}`;
  const formId = useId();
  const reasonId = useId();
  const [localOpen, setLocalOpen] = useState(false);
  const open = controlledOpen ?? localOpen;
  const impacts = useRelayReview(reviewTarget, open);
  const unverified = !!reviewTarget && !impacts.review;
  function setOpen(value: boolean) {
    if (controlledOpen === undefined) setLocalOpen(value);
    onOpenChange?.(value);
  }
  const [busy, setBusy] = useState(false);
  const key = useRef<string | null>(null);
  const locked = useRef(false);
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    void execute();
  };
  async function execute() {
    if (locked.current || disabled || confirmDisabled || unverified) return;
    locked.current = true;
    setBusy(true);
    dismiss(errorId);
    onBusyChange?.(true);
    key.current ??= crypto.randomUUID();
    try {
      const result = await run(key.current, impacts.review?.snapshot);
      key.current = null;
      setOpen(false);
      toast({
        type: 'success',
        title: result.local_only ? '已保存' : '引擎任务已提交',
        description: result.local_only ? undefined : '处理中，等待 Agent 执行并验证。',
      });
      await onDone();
    } catch (error) {
      if (error instanceof Error && error.name === 'AbortError') return;
      const rejected =
        error instanceof ApiError &&
        error.status !== undefined &&
        [400, 403, 404, 409, 422].includes(error.status);
      if (rejected) {
        key.current = null;
        if (reviewTarget) impacts.retry();
        onRejected?.();
      }
      toast({
        id: errorId,
        type: 'error',
        title: rejected ? `无法${title}` : '引擎任务提交未确认',
        description: error instanceof Error ? error.message : '请重试，同一操作会复用请求标识。',
      });
    } finally {
      locked.current = false;
      setBusy(false);
      onBusyChange?.(false);
    }
  }
  if (inline) {
    return (
      <Button
        type="button"
        variant={confirmVariant}
        loading={busy}
        disabled={disabled || confirmDisabled || busy}
        onClick={() => void execute()}
      >
        <Icon size={16} aria-hidden="true" />
        {title}
      </Button>
    );
  }
  const triggerDisabled = disabled || busy;
  const triggerTooltip = triggerDisabled && disabledReason ? disabledReason : '';
  const triggerButton = (
    <DialogTrigger asChild>
      <Button
        type="button"
        variant={variant}
        disabled={triggerDisabled}
        aria-describedby={triggerTooltip ? reasonId : undefined}
        className={triggerTooltip ? 'pointer-events-none' : undefined}
      >
        <Icon size={16} aria-hidden="true" />
        {title}
      </Button>
    </DialogTrigger>
  );
  const triggerControl = triggerTooltip ? (
    <>
      <Tooltip content={triggerTooltip} openOnClick>
        {/* biome-ignore lint/a11y/noNoninteractiveTabindex: Tooltip content must also be reachable by keyboard while the inner button is disabled. */}
        <span tabIndex={0} className="inline-flex cursor-not-allowed rounded-(--radius-control)">
          {triggerButton}
        </span>
      </Tooltip>
      <span id={reasonId} className="sr-only">
        {triggerTooltip}
      </span>
    </>
  ) : (
    triggerButton
  );
  return (
    <Dialog
      open={open}
      onOpenChange={(value) => {
        if (!busy) setOpen(value);
      }}
    >
      {controlledOpen === undefined && triggerControl}
      <DialogContent
        title={title}
        description={description}
        onCloseAutoFocus={
          returnFocus
            ? (event) => {
                event.preventDefault();
                returnFocus();
              }
            : undefined
        }
        footer={
          <>
            {!children && <form id={formId} hidden onSubmit={submit} />}
            <DialogClose asChild>
              <Button type="button" variant="secondary" disabled={busy}>
                取消操作
              </Button>
            </DialogClose>
            <Button
              type="submit"
              form={formId}
              variant={confirmVariant}
              loading={busy}
              disabled={busy || disabled || confirmDisabled || unverified}
            >
              <Check size={16} aria-hidden="true" />
              确认{title}
            </Button>
          </>
        }
      >
        {reviewTarget || children ? (
          <>
            {reviewTarget && <RelayImpactReview state={impacts} refresh={onDone} />}
            {children && (
              <form id={formId} onSubmit={submit}>
                {children(busy || key.current !== null)}
              </form>
            )}
          </>
        ) : null}
      </DialogContent>
    </Dialog>
  );
}
