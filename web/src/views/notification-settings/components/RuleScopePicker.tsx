import { Check, ChevronDown, ChevronRight } from 'lucide-react';
import { type KeyboardEvent, useCallback, useEffect, useId, useRef, useState } from 'react';
import type { AlertRule } from '@/api/alerts';
import { listNodeOptions, type NodeOption } from '@/api/nodes';
import { Button } from '@/components/arc/button/button';
import {
  Popover,
  PopoverClose,
  PopoverContent,
  PopoverTrigger,
} from '@/components/arc/popover/popover';
import { useCategoryCatalog } from '@/components/node-classification/use-category-catalog';
import ScrollListEnd from '@/components/scroll-list-end';
import { PickerSearch } from '@/components/scroll-picker';
import { optionId, useScrollList } from '@/hooks/use-scroll-list';
import { focusSwitcher } from '@/hooks/use-switcher-list';
import type { Scope } from './rule-condition';

const labels = {
  node: '服务器',
  group: '分组',
  tag: '标签',
  category: '分组或标签',
  removed: '已移除',
};
type Kind = keyof typeof labels;
type Option = NodeOption & { kind: Kind };
const fields = {
  category: { label: '匹配任一分组或标签', placeholder: '选择分组或标签', kinds: ['group', 'tag'] },
  some: { label: '服务器', placeholder: '选择服务器', kinds: ['node'] },
  exclude: {
    label: '排除规则（可选）',
    placeholder: '选择要排除的服务器、分组或标签',
    kinds: ['node', 'group', 'tag'],
  },
} as const;

function useServerOptions(query: string | null, debounceMs = 0) {
  const fetchPage = useCallback(
    (index: number, signal: AbortSignal, size: number) =>
      listNodeOptions(index, query ?? '', signal, size),
    [query],
  );
  return useScrollList({
    fetchPage,
    keyOf: optionId,
    enabled: query !== null,
    debounceMs: query ? debounceMs : 0,
    errorTitle: '未能读取服务器',
  });
}

export function useRuleOptions(scope: Scope, rule: AlertRule) {
  const [browseCategories, setBrowseCategories] = useState(false);
  const [picked, setPicked] = useState(new Map<string, string>());
  const needCatalog =
    scope === 'category' || (scope === 'all' && !!rule.exclude_categories?.length);
  const { catalog, loading, refresh } = useCategoryCatalog(needCatalog || browseCategories);
  // Browsing and searching must not change the labels of existing selections.
  // A single saved ID can be resolved without walking the whole directory.
  const selected = scope === 'some' ? rule.nodes : (rule.exclude_nodes ?? []);
  const missing = selected.filter((id) => !picked.has(id));
  const saved = useServerOptions(missing.length > 1 ? '' : (missing[0] ?? null));
  const nodeNames = new Map(picked);
  for (const item of saved.items ?? []) nodeNames.set(item.id, item.name);
  const finding = saved.hasMore && missing.some((id) => !nodeNames.has(id));
  const { loadMore, failed } = saved;
  useEffect(() => {
    if (finding && !failed) loadMore?.();
  }, [finding, failed, loadMore]);
  return {
    saved,
    nodeNames,
    rememberNode({ id, name }: NodeOption) {
      const retained = new Set([...rule.nodes, ...(rule.exclude_nodes ?? [])]);
      const next = new Map(picked);
      for (const key of next.keys()) if (!retained.has(key)) next.delete(key);
      setPicked(next.set(id, name));
    },
    catalog,
    loading,
    refresh,
    openCategories: () => setBrowseCategories(true),
    ready: (!missing.length || (!!saved.items && !finding)) && (!needCatalog || !!catalog),
  };
}

const batchSize = 32;
const maxNodes = 512;
const maxCategories = 64;

export default function RuleScopePicker({
  mode,
  rule,
  disabled,
  options,
  onChange,
}: {
  mode: keyof typeof fields;
  rule: AlertRule;
  disabled: boolean;
  options: ReturnType<typeof useRuleOptions>;
  onChange: (patch: Partial<AlertRule>) => void;
}) {
  const id = useId();
  const search = useRef<HTMLInputElement>(null);
  const branches = useRef<HTMLDivElement>(null);
  const choices = useRef<HTMLDivElement>(null);
  const selectionFilter = useRef<HTMLButtonElement>(null);
  const done = useRef<HTMLButtonElement>(null);
  const { label, placeholder, kinds } = fields[mode];
  const { saved, nodeNames, catalog, loading, refresh } = options;
  const [open, setOpen] = useState(false);
  const [branch, setBranch] = useState<Kind>();
  const [query, setQuery] = useState('');
  const [limit, setLimit] = useState(batchSize);
  const [selectedOnly, setSelectedOnly] = useState(false);
  const exclude = mode === 'exclude';
  const nodeIds = (exclude ? rule.exclude_nodes : mode === 'some' ? rule.nodes : []) ?? [];
  const categoryIds =
    (exclude ? rule.exclude_categories : mode === 'category' ? rule.categories : []) ?? [];
  const byId = new Map(catalog?.items.map((c) => [c.id, c]));
  const selected: Option[] = [
    ...nodeIds.map((id) => ({
      kind: 'node' as const,
      id,
      name: nodeNames.get(id) ?? (saved.items && !saved.hasMore ? '已移除的服务器' : id),
    })),
    ...categoryIds.map(
      (id): Option => byId.get(id) ?? { kind: catalog ? 'removed' : 'category', id, name: id },
    ),
  ];
  const display = (item: Option) => `${labels[item.kind]} / ${item.name}`;
  const summary = selected.slice(0, 2).map(display).join('、');
  const active =
    branch ??
    (mode === 'category' &&
    !catalog?.items.some((c) => c.kind === 'group') &&
    catalog?.items.some((c) => c.kind === 'tag')
      ? 'tag'
      : kinds[0]);
  const servers = active === 'node';
  const atLimit = servers ? nodeIds.length >= maxNodes : categoryIds.length >= maxCategories;
  const searchLabel = selectedOnly
    ? '搜索已选项'
    : servers
      ? '搜索服务器名称或 ID'
      : `搜索${labels[active]}`;
  const term = query.trim();
  const nodes = useServerOptions(open && servers && !selectedOnly ? term : null, 180);
  const filter = servers && !selectedOnly ? '' : term.toLowerCase();
  const candidates: Option[] = selectedOnly
    ? selected
    : servers
      ? (nodes.items ?? []).map(({ id, name }) => ({ id, name, kind: 'node' }))
      : (catalog?.items ?? []).filter((c) => c.kind === active);
  const matches = candidates.filter(
    (item) =>
      !filter || item.name.toLowerCase().includes(filter) || item.id.toLowerCase().includes(filter),
  );
  const progress = selectedOnly
    ? saved.failed
      ? saved
      : {}
    : servers
      ? nodes
      : {
          loading,
          failed: !catalog && !loading,
          loadMore: !catalog && !loading ? () => void refresh() : undefined,
        };
  function resetSearch(value = '') {
    setQuery(value);
    setLimit(batchSize);
  }
  function navigate(event: KeyboardEvent<HTMLDivElement>) {
    if (
      event.defaultPrevented ||
      event.nativeEvent.isComposing ||
      event.altKey ||
      event.metaKey ||
      event.ctrlKey
    )
      return;
    const { target, key } = event;
    const firstChoice = () =>
      choices.current?.querySelector<HTMLButtonElement>('button:enabled')?.focus();
    if (target === search.current && key === 'ArrowDown') {
      event.preventDefault();
      firstChoice();
      return;
    }
    if (!(target instanceof HTMLButtonElement)) return;
    const column = target.parentElement;
    if (!column || (column !== branches.current && column !== choices.current)) return;
    if (key === 'ArrowRight' && column === branches.current) {
      event.preventDefault();
      if (target.getAttribute('aria-pressed') !== 'true') target.click();
      requestAnimationFrame(firstChoice);
    } else if (key === 'ArrowLeft') {
      event.preventDefault();
      const activeBranch =
        branches.current?.querySelector<HTMLButtonElement>('[aria-pressed=true]');
      (activeBranch ?? search.current)?.focus();
    } else if (key === 'ArrowDown' || key === 'ArrowUp') {
      event.preventDefault();
      const buttons = Array.from(column.querySelectorAll<HTMLButtonElement>('button:enabled'));
      const next = buttons[buttons.indexOf(target) + (key === 'ArrowDown' ? 1 : -1)];
      if (next) {
        next.focus();
        if (column === branches.current) next.click();
      } else if (key === 'ArrowUp') search.current?.focus();
    }
  }
  function update(nodes: string[], categories: string[]) {
    if (exclude) onChange({ exclude_nodes: nodes, exclude_categories: categories });
    else if (mode === 'some') onChange({ nodes });
    else onChange({ categories });
  }
  function toggle(item: Option, button: HTMLButtonElement) {
    if (selectedOnly) {
      // The current row disappears as soon as it is unchecked.
      const sibling =
        button.nextElementSibling instanceof HTMLButtonElement
          ? button.nextElementSibling
          : button.previousElementSibling;
      if (sibling instanceof HTMLButtonElement) sibling.focus();
      else selectionFilter.current?.focus();
    }
    const change = (ids: string[]) =>
      ids.includes(item.id) ? ids.filter((id) => id !== item.id) : [...ids, item.id];
    if (item.kind === 'node') {
      if (!nodeIds.includes(item.id)) options.rememberNode(item);
      update(change(nodeIds), categoryIds);
    } else update(nodeIds, change(categoryIds));
  }

  return (
    <div className="grid min-w-0 gap-2 text-(length:--text-sm) tabular-nums">
      <label htmlFor={id} className="font-medium">
        {label}
      </label>
      <Popover
        modal
        open={open}
        onOpenChange={(open) => {
          setOpen(open);
          if (!open) return;
          setBranch(undefined);
          setSelectedOnly(false);
          resetSearch();
        }}
      >
        <PopoverTrigger
          id={id}
          type="button"
          disabled={disabled}
          aria-describedby={`${id}-summary`}
          aria-busy={(nodeIds.length > 0 && saved.loading) || (categoryIds.length > 0 && loading)}
          className="flex min-h-(--control-height-md) min-w-0 cursor-pointer items-center gap-2 rounded-(--radius-control) border border-text-muted bg-surface px-3 text-left hover:bg-surface-muted disabled:cursor-not-allowed disabled:opacity-50"
        >
          <span
            id={`${id}-summary`}
            className={`flex min-w-0 flex-1 items-center gap-2 ${summary ? '' : 'text-text-secondary'}`}
          >
            <span className="flex-1 truncate">{summary || placeholder}</span>
            {selected.length > 1 && (
              <span className="shrink-0 text-text-secondary">共 {selected.length} 项</span>
            )}
          </span>
          <ChevronDown aria-hidden="true" size={16} className="shrink-0 text-text-secondary" />
        </PopoverTrigger>
        <PopoverContent
          aria-label={label}
          onOpenAutoFocus={(event) => focusSwitcher(event, search.current)}
          onKeyDown={navigate}
          className="flex w-(--radix-popover-trigger-width)! max-w-[calc(100vw-20px)]! flex-col overflow-hidden p-0! text-(length:--text-sm) tabular-nums"
        >
          <div className="shrink-0 border-b border-border p-2">
            <PickerSearch
              ref={search}
              label={searchLabel}
              placeholder={searchLabel}
              value={query}
              onValueChange={resetSearch}
            />
          </div>
          <div className="flex min-h-0 h-60">
            {kinds.length > 1 && !selectedOnly && (
              <div
                ref={branches}
                role="group"
                aria-label="选项类型"
                className="w-28 shrink-0 overflow-y-auto border-r border-border p-1"
              >
                {kinds.map((kind) => {
                  const count = selected.filter((item) => item.kind === kind).length;
                  return (
                    <button
                      type="button"
                      key={kind}
                      aria-label={labels[kind]}
                      aria-pressed={kind === active}
                      aria-controls={`${id}-choices`}
                      className="flex min-h-11 w-full cursor-pointer items-center gap-1 rounded-(--radius-control) px-2 hover:bg-surface-muted aria-pressed:bg-(--table-row-selected) aria-pressed:font-medium"
                      onClick={() => {
                        if (kind !== 'node') options.openCategories();
                        setBranch(kind);
                        resetSearch();
                      }}
                    >
                      {labels[kind]}
                      {count > 0 && (
                        <span className="text-(length:--text-xs) text-text-secondary">{count}</span>
                      )}
                      {kind === active && (
                        <ChevronRight size={16} aria-hidden="true" className="ml-auto shrink-0" />
                      )}
                    </button>
                  );
                })}
              </div>
            )}
            <div
              ref={choices}
              id={`${id}-choices`}
              key={`${active}:${selectedOnly}:${term}`}
              role="group"
              aria-label={selectedOnly ? '已选项' : labels[active]}
              aria-busy={progress.loading}
              className="min-w-0 flex-1 overflow-y-auto overscroll-contain p-1"
            >
              {matches.slice(0, limit).map((item) => {
                const node = item.kind === 'node';
                const ids = node ? nodeIds : categoryIds;
                const checked = ids.includes(item.id);
                return (
                  <button
                    type="button"
                    key={`${item.kind}:${item.id}`}
                    aria-pressed={checked}
                    disabled={disabled || (!checked && atLimit)}
                    onClick={(event) => toggle(item, event.currentTarget)}
                    className="flex min-h-11 w-full cursor-pointer items-center justify-between gap-2 rounded-(--radius-control) px-3 py-2 text-left hover:bg-surface-muted disabled:cursor-not-allowed disabled:opacity-50 aria-pressed:bg-(--table-row-selected)"
                  >
                    <span className="min-w-0 wrap-anywhere">
                      {selectedOnly ? display(item) : item.name}
                      {node && item.id !== item.name && (
                        <span className="block text-(length:--text-xs) text-text-secondary">
                          {item.id}
                        </span>
                      )}
                    </span>
                    {checked && <Check aria-hidden="true" size={16} className="shrink-0" />}
                  </button>
                );
              })}
              <ScrollListEnd
                list={
                  matches.length > limit
                    ? { loadMore: () => setLimit(limit + batchSize) }
                    : progress
                }
              />
              {!matches.length && !progress.loading && !progress.failed && !progress.loadMore && (
                <p role="status" className="p-3 text-center text-text-secondary">
                  {term ? '没有匹配项' : selectedOnly ? '尚未选择' : `暂无${labels[active]}`}
                </p>
              )}
            </div>
          </div>
          {!selectedOnly && atLimit && (
            <p
              role="status"
              className="shrink-0 px-3 py-1 text-(length:--text-xs) text-text-secondary"
            >
              {servers
                ? `最多选择 ${maxNodes} 台服务器`
                : `分组和标签合计最多选择 ${maxCategories} 项`}
            </p>
          )}
          <div className="flex shrink-0 flex-wrap items-center justify-between gap-1 border-t border-border p-2">
            <Button
              ref={selectionFilter}
              type="button"
              variant="ghost"
              size="sm"
              aria-pressed={selectedOnly}
              disabled={!selectedOnly && !selected.length}
              onClick={() => {
                setSelectedOnly(!selectedOnly);
                resetSearch();
              }}
            >
              {selectedOnly ? '查看全部' : `已选 ${selected.length} 项`}
            </Button>
            <Button
              type="button"
              variant="ghost"
              size="sm"
              disabled={!selected.length || disabled}
              onClick={() => {
                done.current?.focus();
                update([], []);
                setSelectedOnly(false);
                resetSearch();
              }}
            >
              清空
            </Button>
            <PopoverClose asChild>
              <Button ref={done} type="button" variant="secondary" size="sm">
                完成
              </Button>
            </PopoverClose>
          </div>
        </PopoverContent>
      </Popover>
      {exclude && summary && (
        <p className="text-(length:--text-xs) text-text-secondary">
          命中任一排除条件的服务器不参与此规则。
        </p>
      )}
    </div>
  );
}
