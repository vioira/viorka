import { ChevronLeft, ChevronRight, ChevronsLeft, ChevronsRight, Ellipsis } from 'lucide-react';
import { type MouseEvent, useEffect, useLayoutEffect, useRef } from 'react';
import { Button } from '@/components/arc/button/button';
import { Select } from '@/components/arc/select/select';
import { jumpPage, pageItems, pageSizes } from './pages';

type PaginationProps = {
  label: string;
  page: number;
  onPageChange: (page: number) => void;
  total: number;
  pageSize: number;
  onPageSizeChange: (size: number) => void;
  maxPageSize?: number;
  busy?: boolean;
};

const pageButton =
  'min-w-(--control-height-md) px-2! tabular-nums aria-disabled:opacity-50 disabled:opacity-50!';

export default function Pagination({
  label,
  page,
  total,
  onPageChange,
  onPageSizeChange,
  maxPageSize = 100,
  busy = false,
  pageSize,
}: PaginationProps) {
  const last = Math.max(1, Math.ceil(total / pageSize));
  const current = Math.min(Math.max(1, page), last);
  useEffect(() => {
    if (!busy && page > last) onPageChange(last);
  }, [busy, page, last, onPageChange]);
  const items = pageItems(current, last);
  const navigation = useRef<HTMLElement>(null);
  const lastTrigger = useRef<{ button: HTMLButtonElement; page: number } | null>(null);
  const sizeTrigger = useRef<HTMLButtonElement>(null);
  const requestedSize = useRef<number | null>(null);

  useLayoutEffect(() => {
    const trigger = lastTrigger.current;
    lastTrigger.current = null;
    const focused = document.activeElement;
    if (
      trigger?.page === current &&
      (!trigger.button.isConnected || trigger.button.disabled) &&
      (focused === document.body || focused === trigger.button)
    ) {
      navigation.current?.querySelector<HTMLButtonElement>('[aria-current="page"]')?.focus();
    }
  }, [current]);

  useLayoutEffect(() => {
    if (busy || requestedSize.current !== pageSize) return;
    requestedSize.current = null;
    const trigger = sizeTrigger.current;
    // Arc normally returns focus when the menu closes. A request can disable the trigger first.
    if (trigger && document.activeElement?.contains(trigger)) trigger.focus();
  }, [busy, pageSize]);

  function go(event: MouseEvent<HTMLButtonElement>, target: number) {
    if (busy || target < 1 || target > last || target === current) return;
    lastTrigger.current =
      event.currentTarget === document.activeElement
        ? { button: event.currentTarget, page: target }
        : null;
    onPageChange(target);
  }

  return (
    <nav
      ref={navigation}
      aria-label={label}
      className="flex min-w-0 flex-wrap items-center justify-between gap-2 sm:justify-end sm:gap-x-4"
    >
      <span role="status" className="text-(length:--text-xs) text-text-secondary tabular-nums">
        共 {total} 条，第 {current} / {last} 页
      </span>
      <div
        className={`flex min-w-0 flex-wrap items-center justify-center gap-1 max-sm:order-last max-sm:w-full sm:justify-end sm:gap-2 ${last === 1 ? 'max-sm:hidden' : ''}`}
        aria-busy={busy}
      >
        <Button
          type="button"
          variant="ghost"
          className={pageButton}
          aria-label="上一页"
          disabled={current === 1}
          aria-disabled={busy || undefined}
          onClick={(event) => go(event, current - 1)}
        >
          <ChevronLeft size={16} aria-hidden="true" />
        </Button>
        {items.map((item) => {
          if (typeof item === 'number') {
            const active = item === current;
            const hideOnNarrowScreen = items.length > 3 && item !== 1 && item !== last && !active;
            return (
              <Button
                key={item}
                type="button"
                variant={active ? 'secondary' : 'ghost'}
                className={`${pageButton} aria-[current=page]:border-accent!${hideOnNarrowScreen ? ' max-sm:hidden!' : ''}`}
                aria-current={active ? 'page' : undefined}
                aria-label={`第 ${item} 页`}
                aria-disabled={busy || undefined}
                onClick={(event) => go(event, item)}
              >
                {item}
              </Button>
            );
          }
          const target = jumpPage(current, last, item);
          const Arrow = item === 'back' ? ChevronsLeft : ChevronsRight;
          const jumpLabel = `向${item === 'back' ? '前' : '后'}跳到第 ${target} 页`;
          return (
            <Button
              key={item}
              type="button"
              variant="ghost"
              className={`${pageButton} group max-sm:hidden!`}
              aria-label={jumpLabel}
              title={jumpLabel}
              aria-disabled={busy || undefined}
              onClick={(event) => go(event, target)}
            >
              <Ellipsis
                size={16}
                aria-hidden="true"
                className="group-hover:hidden group-focus-visible:hidden"
              />
              <Arrow
                size={16}
                aria-hidden="true"
                className="hidden group-hover:block group-focus-visible:block"
              />
            </Button>
          );
        })}
        <Button
          type="button"
          variant="ghost"
          className={pageButton}
          aria-label="下一页"
          disabled={current === last}
          aria-disabled={busy || undefined}
          onClick={(event) => go(event, current + 1)}
        >
          <ChevronRight size={16} aria-hidden="true" />
        </Button>
      </div>
      <div className="ml-auto w-28 shrink-0 sm:ml-0 sm:w-32">
        <Select
          ref={sizeTrigger}
          label="每页条数"
          hideLabel
          className="tabular-nums lg:border-border-strong!"
          value={String(pageSize)}
          options={pageSizes
            .filter((size) => size <= maxPageSize)
            .map((size) => ({
              value: String(size),
              label: `${size} 条/页`,
            }))}
          disabled={busy}
          onValueChange={(value) => {
            requestedSize.current = Number(value);
            onPageSizeChange(Number(value));
          }}
        />
      </div>
    </nav>
  );
}
