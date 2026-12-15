import { Check, ChevronDown } from 'lucide-react';
import { type ComponentProps, useId, useState } from 'react';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/arc/popover/popover';
import { SearchField } from '@/components/arc/search-field/search-field';
import ScrollListEnd, { type ScrollProgress } from '@/components/scroll-list-end';

export function PickerSearch(
  props: Pick<
    ComponentProps<typeof SearchField>,
    'label' | 'placeholder' | 'value' | 'onValueChange' | 'ref'
  >,
) {
  return (
    <div className="min-w-0 [&_:has(>input)]:border-text-muted! [&_:has(>input:focus)]:border-(--accent-strong)!">
      <SearchField
        {...props}
        hideLabel
        className="placeholder:text-text-secondary!"
        onKeyDown={(event) => {
          if (event.key === 'Enter') event.preventDefault();
        }}
      />
    </div>
  );
}

// Local searches keep reading pages until a match or the end. For server searches,
// null means closed and an empty string requests the first unfiltered batch.
export default function ScrollPicker({
  list,
  label,
  hideLabel,
  remoteSearch,
  searchLabel,
  placeholder,
  value,
  options,
  onValueChange,
}: {
  list: ScrollProgress & { hasMore: boolean };
  label: string;
  hideLabel?: boolean;
  remoteSearch?: { query: string | null; onChange: (query: string | null) => void };
  searchLabel: string;
  placeholder: string;
  value?: string;
  options: { value: string; label: string; detail?: string }[];
  onValueChange: (value: string) => void;
}) {
  const id = useId();
  const [localQuery, setLocalQuery] = useState<string | null>(null);
  const { query, onChange: setQuery } = remoteSearch ?? {
    query: localQuery,
    onChange: setLocalQuery,
  };
  const open = query !== null;
  const search = (query ?? '').trim().toLowerCase();
  const matches = remoteSearch
    ? options
    : options.filter((option) => option.label.toLowerCase().includes(search));
  const selected = options.find((option) => option.value === value);
  const empty = !options.length && !list.hasMore;
  function changeOpen(next: boolean) {
    setQuery(next ? '' : null);
  }
  return (
    <div className="grid min-w-0 gap-2">
      <label
        htmlFor={id}
        className={
          hideLabel ? 'sr-only' : 'text-(length:--text-sm) font-medium text-text-secondary'
        }
      >
        {label}
      </label>
      <Popover open={open} onOpenChange={changeOpen}>
        <PopoverTrigger asChild>
          <button
            id={id}
            aria-describedby={`${id}-value`}
            type="button"
            disabled={!remoteSearch && !open && empty}
            className="flex min-h-(--control-height-md) w-full min-w-0 cursor-pointer items-center justify-between gap-2 rounded-(--radius-control) border border-text-muted bg-(--input-background) px-3 text-left text-(length:--text-sm) hover:bg-surface-muted disabled:cursor-not-allowed disabled:opacity-50"
          >
            <span
              id={`${id}-value`}
              className="min-w-0 truncate tabular-nums"
              title={selected?.label}
            >
              {selected?.label ?? placeholder}
            </span>
            <ChevronDown size={16} className="shrink-0" aria-hidden="true" />
          </button>
        </PopoverTrigger>
        <PopoverContent
          align="start"
          aria-label={label}
          className="flex max-h-(--radix-popover-content-available-height) w-(--radix-popover-trigger-width)! min-w-[min(18rem,calc(100vw-20px))]! max-w-[calc(100vw-20px)]! flex-col overflow-hidden p-0!"
        >
          <div className="border-b border-border-subtle p-2.5">
            <PickerSearch
              label={searchLabel}
              placeholder={searchLabel}
              value={query ?? ''}
              onValueChange={setQuery}
            />
          </div>
          <div
            key={search}
            role="region"
            aria-label={`${label}列表`}
            aria-busy={list.loading}
            tabIndex={list.hasMore ? 0 : undefined}
            className="min-h-0 max-h-80 space-y-1 overflow-y-auto overscroll-contain p-2"
          >
            {matches.map((option) => (
              <button
                key={option.value}
                type="button"
                aria-pressed={option.value === value}
                className="flex min-h-11 w-full cursor-pointer items-center justify-between gap-2 rounded-(--radius-control) border border-transparent px-3 py-2 text-left text-(length:--text-sm) tabular-nums hover:bg-surface-muted aria-pressed:border-accent aria-pressed:bg-(--table-row-selected)"
                onClick={() => {
                  onValueChange(option.value);
                  changeOpen(false);
                }}
              >
                <span className="min-w-0 wrap-anywhere">
                  {option.label}
                  {option.detail && (
                    <span className="block text-(length:--text-xs) text-text-secondary">
                      {option.detail}
                    </span>
                  )}
                </span>
                {option.value === value && (
                  <Check size={16} className="shrink-0 text-accent" aria-hidden="true" />
                )}
              </button>
            ))}
            {open && <ScrollListEnd list={list} />}
            {!matches.length && !list.hasMore && !list.loading && !list.failed && (
              <p
                role="status"
                className="py-3 text-center text-(length:--text-sm) text-text-secondary"
              >
                {search ? '没有匹配项' : placeholder}
              </p>
            )}
          </div>
        </PopoverContent>
      </Popover>
    </div>
  );
}
