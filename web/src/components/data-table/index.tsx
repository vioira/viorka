import { Columns3, SlidersHorizontal } from 'lucide-react';
import {
  type ReactNode,
  useCallback,
  useEffect,
  useEffectEvent,
  useId,
  useMemo,
  useState,
} from 'react';
import { Button } from '@/components/arc/button/button';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/arc/popover/popover';
import {
  type DataColumn,
  SortableDataTable,
  type SortableDataTableProps,
} from '@/components/arc/sortable-data-table/sortable-data-table';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import EmptyStates, { type EmptyStatesProps } from '@/components/empty-states';

export type {
  DataColumn,
  DataColumnMobileRole,
  DataTableMobileMode,
} from '@/components/arc/sortable-data-table/sortable-data-table';

export interface DataTableColumnControls {
  storageKey?: string;
  defaultHidden?: string[];
  alwaysVisible?: string[];
  label?: string;
}

export type DataTableProps<T extends Record<string, unknown>> = Omit<
  SortableDataTableProps<T>,
  'busy' | 'emptyContent' | 'showSkeleton'
> & {
  loading?: boolean;
  loaded?: boolean;
  emptyState?: Omit<EmptyStatesProps, 'title'>;
  unknownMessage?: string;
  error?: string;
  onRetry?: () => void;
  columnControls?: DataTableColumnControls;
  toolbarStart?: ReactNode;
};

/** Shared table boundary: Arc owns sorting, keyboard access and responsive rows. */
export default function DataTable<T extends Record<string, unknown>>({
  loading = false,
  loaded,
  emptyState,
  unknownMessage,
  error,
  onRetry,
  caption = '数据列表',
  emptyMessage = '暂无数据',
  columns,
  columnControls,
  toolbarStart,
  compact = false,
  ...props
}: DataTableProps<T>) {
  const hasResult = loaded ?? (!loading && !error);
  const showSkeleton = loading && !hasResult && props.rows.length === 0;
  const id = useId();
  const { toast, dismiss } = useToastStack();
  const retry = useEffectEvent(() => onRetry?.());
  const canRetry = !!onRetry;
  useEffect(() => {
    if (error)
      toast({
        id,
        type: 'error',
        title: `${caption}加载失败`,
        description: error,
        action: canRetry ? { label: '重新加载', onClick: () => retry() } : undefined,
      });
    else dismiss(id);
  }, [id, error, caption, canRetry, toast, dismiss]);

  const hasColumnControls = Boolean(columnControls);
  const storageKey = columnControls?.storageKey;
  const defaultHiddenKey = columnControls?.defaultHidden?.join('\u0000') ?? '';
  const alwaysVisibleSet = useMemo(
    () => new Set(columnControls?.alwaysVisible ?? []),
    [columnControls?.alwaysVisible],
  );
  const [hiddenKeys, setHiddenKeys] = useState<string[]>(() => columnControls?.defaultHidden ?? []);

  useEffect(() => {
    if (!hasColumnControls) return;
    const defaults = defaultHiddenKey ? defaultHiddenKey.split('\u0000') : [];
    if (!storageKey) {
      setHiddenKeys(defaults);
      return;
    }
    try {
      const raw = localStorage.getItem(storageKey);
      if (raw !== null) {
        const parsed = JSON.parse(raw);
        if (Array.isArray(parsed)) {
          setHiddenKeys(parsed.filter((item): item is string => typeof item === 'string'));
          return;
        }
      }
    } catch {
      // 忽略损坏的列偏好配置并回退默认值。
    }
    setHiddenKeys(defaults);
  }, [hasColumnControls, storageKey, defaultHiddenKey]);

  const updateHiddenKeys = useCallback(
    (next: string[]) => {
      const sanitized = next.filter((key) => !alwaysVisibleSet.has(key));
      setHiddenKeys(sanitized);
      if (storageKey) {
        try {
          localStorage.setItem(storageKey, JSON.stringify(sanitized));
        } catch {
          // 忽略本地存储写入失败，当前会话仍保留列显示状态。
        }
      }
    },
    [alwaysVisibleSet, storageKey],
  );

  const hiddenSet = useMemo(
    () => new Set(hiddenKeys.filter((key) => !alwaysVisibleSet.has(key))),
    [hiddenKeys, alwaysVisibleSet],
  );

  const visibleColumns: DataColumn<T>[] = useMemo(() => {
    if (!columnControls) return columns;
    const filtered = columns.filter((col) => !hiddenSet.has(col.key));
    return filtered.length > 0 ? filtered : columns.slice(0, 1);
  }, [columnControls, columns, hiddenSet]);

  const defaultHiddenSet = useMemo(
    () => new Set(columnControls?.defaultHidden ?? []),
    [columnControls?.defaultHidden],
  );
  const isCustomized = columns.some(
    ({ key }) => !alwaysVisibleSet.has(key) && hiddenSet.has(key) !== defaultHiddenSet.has(key),
  );

  const hasToolbar = columnControls || toolbarStart;
  const ColumnsIcon = compact ? Columns3 : SlidersHorizontal;
  return (
    <div
      className={
        compact
          ? 'min-w-0 overflow-hidden rounded-(--radius-surface) border border-border bg-surface'
          : hasToolbar
            ? 'min-w-0 space-y-2.5'
            : 'min-w-0'
      }
    >
      {hasToolbar && (
        <div
          className={`flex flex-wrap items-center justify-between gap-2 ${compact ? 'border-b border-border-subtle px-3 py-2' : ''}`}
        >
          <div className="min-w-0 flex-1">{toolbarStart}</div>
          {columnControls && (
            <Popover>
              <PopoverTrigger asChild>
                <Button type="button" size="sm" variant={compact ? 'ghost' : 'secondary'}>
                  <ColumnsIcon size={compact ? 16 : 14} strokeWidth={1.75} aria-hidden="true" />
                  <span>{columnControls.label ?? '列显示'}</span>
                  {visibleColumns.length < columns.length && (
                    <span className="text-(length:--text-xs) text-text-secondary tabular-nums">
                      ({visibleColumns.length}/{columns.length})
                    </span>
                  )}
                </Button>
              </PopoverTrigger>
              <PopoverContent
                align="end"
                aria-label="显示列"
                className={compact ? 'w-88' : 'w-56 p-3'}
              >
                <div className="mb-2 flex items-center justify-between gap-2 border-b-[1px] border-border-subtle pb-2">
                  <span className="text-(length:--text-xs) font-medium text-foreground tabular-nums">
                    显示列 ({visibleColumns.length}/{columns.length})
                  </span>
                  {(compact || isCustomized) && (
                    <Button
                      type="button"
                      size="sm"
                      variant="ghost"
                      disabled={!isCustomized}
                      className="h-auto px-1.5 py-0.5 text-(length:--text-xs)"
                      onClick={() => updateHiddenKeys(columnControls.defaultHidden ?? [])}
                    >
                      恢复默认
                    </Button>
                  )}
                </div>
                <div
                  className={
                    compact
                      ? 'grid gap-x-2 min-[360px]:grid-cols-2'
                      : 'max-h-64 space-y-1.5 overflow-y-auto pr-1'
                  }
                >
                  {columns.map((column) => {
                    const locked = alwaysVisibleSet.has(column.key);
                    const checked = !hiddenSet.has(column.key);
                    const onlyRemaining = checked && visibleColumns.length <= 1;
                    return (
                      <div key={column.key} className="py-0.5">
                        <Checkbox
                          label={column.label}
                          checked={checked}
                          disabled={locked || onlyRemaining}
                          onCheckedChange={(state) => {
                            const shouldShow = state === true;
                            if (shouldShow) {
                              updateHiddenKeys(hiddenKeys.filter((k) => k !== column.key));
                            } else if (!onlyRemaining && !locked) {
                              updateHiddenKeys([
                                ...hiddenKeys.filter((k) => k !== column.key),
                                column.key,
                              ]);
                            }
                          }}
                        />
                      </div>
                    );
                  })}
                </div>
              </PopoverContent>
            </Popover>
          )}
        </div>
      )}
      <span className="sr-only" role="status">
        {loading ? `正在${showSkeleton ? '加载' : '刷新'}${caption}` : ''}
      </span>
      <SortableDataTable
        mobileMode={columns.some((column) => column.mobileRole) ? 'card' : 'scroll'}
        {...props}
        compact={compact}
        columns={visibleColumns}
        caption={caption}
        showSkeleton={showSkeleton}
        busy={loading}
        emptyContent={
          <EmptyStates
            headingLevel={3}
            compact
            {...(hasResult ? emptyState : { variant: 'unknown' })}
            title={hasResult ? emptyMessage : (unknownMessage ?? `${caption}尚未读取`)}
          />
        }
      />
    </div>
  );
}
