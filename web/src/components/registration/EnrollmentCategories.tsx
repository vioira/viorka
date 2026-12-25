import { Check, ChevronDown, Plus, RefreshCw } from 'lucide-react';
import { type KeyboardEvent, useId, useState } from 'react';
import type { Catalog, Category } from '@/api/public-status';
import type { EnrollmentSettings } from '@/api/registration-tokens';
import { Button } from '@/components/arc/button/button';
import { Drawer, DrawerContent, DrawerTrigger } from '@/components/arc/drawer/drawer';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/arc/popover/popover';
import InitialSkeleton from '@/components/initial-skeleton';
import {
  MAX_CATEGORY_ITEMS,
  validateCategoryDraftName,
} from '@/components/node-classification/category-mutations';
import type { useCategoryCatalog } from '@/components/node-classification/use-category-catalog';
import ScrollListEnd from '@/components/scroll-list-end';
import { PickerSearch } from '@/components/scroll-picker';
import { useResponsiveOverlay } from '@/hooks/use-mobile-viewport';
import { useToastFeedback } from '@/hooks/use-toast-feedback';

function categoryStillMatches(items: Category[], selected: Category) {
  return items.some(
    (item) =>
      item.id === selected.id &&
      item.kind === selected.kind &&
      item.name === selected.name &&
      item.shared === selected.shared,
  );
}

export function enrollmentCategories(
  selected: Category[],
  catalog: Catalog | null,
): EnrollmentSettings['categories'] {
  if (!selected.length) return undefined;
  if (!catalog) throw new Error('请重新读取分组与标签。');
  const items = [...catalog.items];
  return {
    revision: catalog.revision,
    items: selected.map((item) => {
      const { kind, id, name } = item;
      if (id) {
        if (!categoryStillMatches(items, item)) {
          throw new Error('所选分组或标签已变化，请移除后重新选择。');
        }
        return { kind, id };
      }
      if (items.length >= MAX_CATEGORY_ITEMS)
        throw new Error(`分组与标签总数已达 ${MAX_CATEGORY_ITEMS} 项。`);
      const error = validateCategoryDraftName(items, kind, name);
      if (error) throw new Error(error);
      items.push(item);
      return { kind, name };
    }),
  };
}

type Props = {
  catalogState: ReturnType<typeof useCategoryCatalog>;
  selected: Category[];
  onChange: (selected: Category[]) => void;
};

export function EnrollmentCategories({ catalogState, selected, onChange }: Props) {
  const { catalog, loading, refresh } = catalogState;
  if (!catalog) {
    return (
      <div className="flex min-h-18 items-center" aria-busy={loading}>
        {loading ? (
          <InitialSkeleton label="正在读取分组与标签" lines={2} className="w-full" />
        ) : (
          <Button type="button" variant="secondary" onClick={() => void refresh()}>
            <RefreshCw size={16} aria-hidden="true" />
            重新读取分组与标签
          </Button>
        )}
      </div>
    );
  }
  return (
    <div className="grid min-w-0 grid-cols-2 gap-3 sm:gap-4">
      {(['group', 'tag'] as const).map((kind) => (
        <CategoryPicker
          key={kind}
          kind={kind}
          items={catalog.items}
          selected={selected}
          onChange={onChange}
        />
      ))}
    </div>
  );
}

const batchSize = 30;

function CategoryPicker({
  kind,
  items,
  selected,
  onChange,
}: Omit<Props, 'catalogState'> & { kind: Category['kind']; items: Category[] }) {
  const id = useId();
  const { open, useDrawer, onOpenChange } = useResponsiveOverlay();
  const [search, setSearch] = useState('');
  const [limit, setLimit] = useState(batchSize);
  const [, report] = useToastFeedback('error');
  const group = kind === 'group';
  const label = group ? '分组' : '标签';
  const chosen = selected.filter((item) => item.kind === kind);
  const other = selected.filter((item) => item.kind !== kind);
  const summary = chosen.map((item) => item.name).join('、');
  const term = search.trim().toLowerCase();
  // Keep drafts and removed catalog entries reachable until explicitly deselected.
  const options = [
    ...chosen,
    ...items.filter((item) => item.kind === kind && !chosen.some((c) => c.id === item.id)),
  ];
  const matches = options.filter((item) => item.name.toLowerCase().includes(term));
  const canCreate = term && !matches.some((item) => item.name.toLowerCase() === term);

  function query(value: string) {
    setSearch(value);
    setLimit(batchSize);
  }

  function changeOpen(value: boolean) {
    onOpenChange(value);
    query('');
    report('');
  }

  function closeOnEscape(event: KeyboardEvent) {
    if (event.key === 'Escape') changeOpen(false);
  }

  function choose(item: Category) {
    if (group) {
      onChange(chosen.includes(item) ? other : [...other, item]);
      changeOpen(false);
    } else {
      onChange(chosen.includes(item) ? selected.filter((c) => c !== item) : [...selected, item]);
      query('');
    }
  }

  function create() {
    const name = search.trim();
    const count = items.length + (group ? other : selected).filter((item) => !item.id).length;
    if (count >= MAX_CATEGORY_ITEMS) return report(`分组与标签总数已达 ${MAX_CATEGORY_ITEMS} 项。`);
    const error = validateCategoryDraftName(options, kind, name);
    if (error) return report(error);
    report('');
    choose({ kind, name, id: '', shared: false });
  }

  const Trigger = useDrawer ? DrawerTrigger : PopoverTrigger;
  const placeholder = group ? '未分组' : '选择标签';
  const trigger = (
    <Trigger
      id={id}
      type="button"
      aria-describedby={`${id}-value`}
      className="flex min-h-(--control-height-md) min-w-0 w-full cursor-pointer items-center gap-2 rounded-(--radius-control) border border-text-muted bg-(--input-background) px-3 text-left hover:bg-surface-muted disabled:cursor-not-allowed disabled:opacity-50"
    >
      <span
        id={`${id}-value`}
        title={summary}
        className={`min-w-0 flex-1 truncate ${summary ? '' : 'text-text-secondary'}`}
      >
        {summary || placeholder}
      </span>
      {chosen.length > 2 && (
        <span className="shrink-0 text-text-secondary tabular-nums">{chosen.length} 项</span>
      )}
      <ChevronDown size={16} className="shrink-0 text-text-secondary" aria-hidden="true" />
    </Trigger>
  );

  const body = (
    <>
      <PickerSearch
        label={`搜索或新建${label}`}
        placeholder={`搜索或新建${label}`}
        value={search}
        onValueChange={query}
      />
      <div
        key={term}
        role="group"
        aria-label={`${label}列表`}
        className="min-h-0 max-h-60 overflow-y-auto overscroll-contain"
      >
        {canCreate && (
          <button
            type="button"
            className="flex min-h-11 w-full cursor-pointer items-center gap-2 rounded-(--radius-control) px-3 py-2 text-left font-medium hover:bg-surface-muted"
            onClick={create}
          >
            <Plus size={16} aria-hidden="true" className="shrink-0" />
            <span className="min-w-0 wrap-anywhere">
              新建{label}“{search.trim()}”
            </span>
          </button>
        )}
        {matches.slice(0, limit).map((item) => {
          const checked = chosen.includes(item);
          const stale = item.id && checked && !categoryStillMatches(items, item);
          return (
            <button
              type="button"
              key={item.id || `draft:${item.name}`}
              aria-pressed={checked}
              className="flex min-h-11 w-full cursor-pointer items-center gap-2 rounded-(--radius-control) px-3 py-2 text-left hover:bg-surface-muted aria-pressed:bg-(--table-row-selected)"
              onClick={() => choose(item)}
            >
              <span className="min-w-0 flex-1 wrap-anywhere">{item.name}</span>
              {(!item.id || item.shared || stale) && (
                <span className="shrink-0 text-(length:--text-xs) text-text-secondary">
                  {stale ? '已变更' : item.id ? '公开' : '待新建'}
                </span>
              )}
              {checked && <Check size={16} aria-hidden="true" className="shrink-0" />}
            </button>
          );
        })}
        <ScrollListEnd
          list={matches.length > limit ? { loadMore: () => setLimit(limit + batchSize) } : {}}
        />
        {!options.length && !term && (
          <p role="status" className="p-3 text-center text-text-secondary">
            暂无{label}，输入名称即可新建。
          </p>
        )}
      </div>
    </>
  );
  const actions = (
    <div className="flex w-full items-center justify-between gap-2">
      <Button
        type="button"
        variant="ghost"
        disabled={!chosen.length}
        onClick={() => {
          onChange(other);
          changeOpen(false);
        }}
      >
        {group ? '移出分组' : '清空标签'}
      </Button>
      <Button type="button" variant="secondary" onClick={() => changeOpen(false)}>
        完成
      </Button>
    </div>
  );
  return (
    <div className="grid min-w-0 gap-2">
      <label htmlFor={id} className="font-medium text-text-secondary">
        {label}
      </label>
      {useDrawer ? (
        <Drawer open={open} onOpenChange={changeOpen}>
          {trigger}
          <DrawerContent title={label} side="bottom" footer={actions} onKeyDown={closeOnEscape}>
            <div className="space-y-2">{body}</div>
          </DrawerContent>
        </Drawer>
      ) : (
        <Popover modal open={open} onOpenChange={changeOpen}>
          {trigger}
          <PopoverContent
            aria-label={label}
            onKeyDown={closeOnEscape}
            className="flex w-(--radix-popover-trigger-width) flex-col gap-2 p-2! text-(length:--text-sm)"
          >
            {body}
            {actions}
          </PopoverContent>
        </Popover>
      )}
    </div>
  );
}
