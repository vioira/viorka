import { ArrowLeft, Save, Undo2 } from 'lucide-react';
import { type ReactNode, type RefObject, useEffect, useRef, useState } from 'react';
import { Link, useBeforeUnload, useBlocker, useLocation } from 'react-router';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { Teleport } from '@/components/teleport';
import { listReturnTarget } from '@/hooks/use-list-return';

/** Shared workbench shell for proxy and subscription create/edit routes. */
export default function ProxyWorkbench({
  parentLabel,
  parentPath,
  breadcrumbLabel,
  title,
  subtitle,
  meta,
  form,
  saveLabel,
  saveButtonRef,
  busy,
  disabled,
  dirty,
  backLabel = '返回列表',
  onClose,
  actions,
  children,
}: {
  parentLabel: string;
  parentPath: string;
  breadcrumbLabel: string;
  title: string;
  subtitle?: string;
  meta?: ReactNode;
  form: string;
  saveLabel: string;
  saveButtonRef?: RefObject<HTMLButtonElement | null>;
  busy: boolean;
  disabled?: boolean;
  dirty: boolean;
  backLabel?: string;
  onClose: () => void;
  actions?: ReactNode;
  children: ReactNode;
}) {
  const parent = listReturnTarget(useLocation().state?.listReturn, parentPath);
  const heading = useRef<HTMLHeadingElement>(null);
  const headerAnchor = useRef<HTMLDivElement>(null);
  const previousTrigger = useRef<HTMLElement | null>(null);
  const [headerStuck, setHeaderStuck] = useState(false);
  const blocker = useBlocker(dirty && !busy);

  useBeforeUnload((event) => {
    if (dirty) {
      event.preventDefault();
      event.returnValue = '';
    }
  });

  useEffect(() => {
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    heading.current?.focus();
    return () => {
      if (previous?.isConnected) previous.focus();
    };
  }, []);

  useEffect(() => {
    const anchor = headerAnchor.current;
    const scrollContainer = document.getElementById('panel-content');
    if (!anchor || !scrollContainer) return;
    const topHeader = document.getElementById('panel-top-header');
    const update = () => {
      const contained = getComputedStyle(scrollContainer).overflowY === 'auto';
      const top = contained
        ? scrollContainer.getBoundingClientRect().top
        : (topHeader?.getBoundingClientRect().bottom ?? 0);
      setHeaderStuck(
        (!contained || scrollContainer.scrollTop > 0) &&
          anchor.getBoundingClientRect().top < top + 8,
      );
    };
    const observer = new ResizeObserver(update);
    observer.observe(scrollContainer);
    update();
    document.addEventListener('scroll', update, { capture: true, passive: true });
    window.addEventListener('resize', update);
    return () => {
      observer.disconnect();
      document.removeEventListener('scroll', update, true);
      window.removeEventListener('resize', update);
    };
  }, []);

  useEffect(() => {
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.isComposing || event.keyCode === 229 || event.repeat) return;
      if (!(event.metaKey || event.ctrlKey) || event.altKey || event.shiftKey) return;
      if (event.key.toLowerCase() !== 's') return;
      if (
        document.querySelector('[role="dialog"][data-state="open"], [data-slot="dialog-content"]')
      ) {
        return;
      }
      event.preventDefault();
      if (busy || disabled) return;
      const formElement = document.getElementById(form);
      if (formElement instanceof HTMLFormElement) {
        formElement.requestSubmit(
          saveButtonRef?.current?.form === formElement ? saveButtonRef.current : undefined,
        );
        return;
      }
      saveButtonRef?.current?.click();
    };
    window.addEventListener('keydown', handleKeyDown);
    return () => window.removeEventListener('keydown', handleKeyDown);
  }, [busy, disabled, form, saveButtonRef]);

  return (
    <section className="min-w-0 space-y-4 max-sm:pb-16 sm:space-y-6" aria-label={title}>
      <Teleport to="#panel-header">
        <span
          className="line-clamp-2 wrap-anywhere text-(length:--text-base) font-medium leading-tight sm:truncate sm:text-(length:--text-lg) lg:hidden"
          title={breadcrumbLabel}
        >
          {breadcrumbLabel}
        </span>
        <span className="hidden min-w-0 max-w-full items-center gap-3 text-(length:--text-lg) font-medium lg:inline-flex">
          <Link
            to={parent.to}
            state={parent.state}
            className="shrink-0 text-text-secondary hover:text-foreground"
          >
            {parentLabel}
          </Link>
          <span aria-hidden="true" className="hidden text-text-muted sm:inline">
            /
          </span>
          <span className="hidden truncate text-foreground sm:inline">{breadcrumbLabel}</span>
        </span>
      </Teleport>

      <div ref={headerAnchor} aria-hidden="true" className="m-0! h-0" />
      <header
        className={`sm:sticky max-lg:[@media(height<30rem)]:static top-[calc(3.5rem+env(safe-area-inset-top,0px)+8px)] z-20 mt-0! flex flex-wrap items-center justify-between gap-3 rounded-(--radius-surface) border-[1px] px-4 py-3 sm:gap-4 sm:py-3.5 transition-[background-color,border-color,box-shadow] duration-(--duration-fast) motion-reduce:transition-none lg:top-2 ${
          headerStuck
            ? 'border-border bg-surface sm:bg-background/95 sm:shadow-(--shadow-raised) sm:supports-backdrop-filter:bg-background/85 sm:supports-backdrop-filter:backdrop-blur-md'
            : 'border-border-subtle bg-surface'
        }`}
      >
        <div className="flex min-w-0 flex-wrap items-center gap-3">
          <div className="hidden sm:block">
            <Button
              type="button"
              variant="secondary"
              disabled={busy}
              onClick={(event) => {
                previousTrigger.current = event.currentTarget;
                onClose();
              }}
            >
              <ArrowLeft size={16} strokeWidth={1.75} aria-hidden="true" />
              {backLabel}
            </Button>
          </div>
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              <h2
                ref={heading}
                tabIndex={-1}
                className="wrap-anywhere text-(length:--text-base) font-medium outline-none"
              >
                {title}
              </h2>
              {dirty && (
                <Badge tone="warning" size="sm">
                  未保存更改
                </Badge>
              )}
              {meta}
            </div>
            {subtitle && (
              <p className="mt-1 wrap-anywhere text-(length:--text-xs) text-text-secondary">
                {subtitle}
              </p>
            )}
          </div>
        </div>
        <div className="flex flex-wrap items-center gap-2 max-sm:contents">
          {actions}
          <div
            data-editor-actions=""
            className="max-sm:fixed max-sm:inset-x-0 max-sm:bottom-0 max-sm:z-40 max-sm:grid max-sm:grid-cols-[1fr_2fr] max-sm:gap-2 max-sm:border-t max-sm:border-border max-sm:bg-surface max-sm:pl-[max(1rem,env(safe-area-inset-left))] max-sm:pr-[max(1rem,env(safe-area-inset-right))] max-sm:pt-2 max-sm:pb-[calc(.5rem+env(safe-area-inset-bottom))] sm:contents"
          >
            <Button
              type="button"
              variant="secondary"
              disabled={busy}
              onClick={(event) => {
                previousTrigger.current = event.currentTarget;
                onClose();
              }}
            >
              取消
            </Button>
            <Button
              ref={saveButtonRef}
              type="submit"
              form={form}
              loading={busy}
              disabled={disabled}
            >
              <Save size={16} strokeWidth={1.75} aria-hidden="true" />
              {saveLabel}
            </Button>
          </div>
        </div>
      </header>

      {children}

      <Dialog
        open={blocker.state === 'blocked'}
        onOpenChange={(open) => {
          if (!open && blocker.state === 'blocked') blocker.reset();
        }}
      >
        <DialogContent
          title="放弃未保存的修改？"
          description="离开后，本次修改不会保存。"
          onCloseAutoFocus={(event) => {
            const target = previousTrigger.current?.isConnected
              ? previousTrigger.current
              : heading.current;
            if (target?.isConnected) {
              event.preventDefault();
              target.focus();
            }
          }}
          footer={
            <>
              <Button
                variant="secondary"
                onClick={() => {
                  if (blocker.state === 'blocked') blocker.reset();
                }}
              >
                继续编辑
              </Button>
              <Button
                variant="danger"
                onClick={() => {
                  if (blocker.state === 'blocked') blocker.proceed();
                }}
              >
                <Undo2 size={16} strokeWidth={1.75} aria-hidden="true" />
                放弃修改
              </Button>
            </>
          }
        />
      </Dialog>
    </section>
  );
}
