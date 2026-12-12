import { ListFilter } from 'lucide-react';
import type { RecoveryStatus } from '@/api/subscriptions';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import EmptyStates from '@/components/empty-states';
import { FilterSearch } from '@/components/mobile-filters';
import Pagination from '@/components/pagination';
import { recoveryQueueHint, recoveryStage } from './recovery-meta';

export interface RecoveryEngineListProps {
  items: RecoveryStatus[];
  pageLength: number;
  selectedId: string;
  query: string;
  onQueryChange: (value: string) => void;
  hasFilter: boolean;
  onClearFilters: () => void;
  onSelect: (engineId: string) => void;
  page: number;
  total: number;
  pageSize: number;
  onPageSizeChange: (size: number) => void;
  loading: boolean;
  onPageChange: (value: number) => void;
  inDrawer?: boolean;
}

export default function RecoveryEngineList({
  items,
  pageLength,
  selectedId,
  query,
  onQueryChange,
  hasFilter,
  onClearFilters,
  onSelect,
  page,
  total,
  pageSize,
  onPageSizeChange,
  loading,
  onPageChange,
  inDrawer = false,
}: RecoveryEngineListProps) {
  return (
    <div className="flex min-w-0 flex-col">
      <div className={`space-y-2.5 ${inDrawer ? 'pb-3' : 'border-b border-border-subtle p-3.5'}`}>
        <FilterSearch
          compactPlaceholder="本页节点或引擎"
          hideLabel
          label="搜索本页节点或引擎"
          placeholder="搜索本页节点名或引擎"
          value={query}
          onValueChange={onQueryChange}
        />
        <div className="flex items-center justify-between gap-2 text-(length:--text-xs) text-text-secondary tabular-nums">
          <span>
            {hasFilter ? `本页匹配 ${items.length} / ${pageLength} 项` : `本页 ${pageLength} 项`}
          </span>
          {hasFilter && (
            <button
              type="button"
              onClick={onClearFilters}
              className="border-0 bg-transparent p-0 font-medium text-accent hover:underline"
            >
              清除筛选
            </button>
          )}
        </div>
      </div>

      {items.length === 0 ? (
        <div className={inDrawer ? 'py-4' : 'p-4'}>
          <EmptyStates
            headingLevel={3}
            compact
            variant="no-results"
            title="没有匹配的受隔离引擎"
            description="尝试调整筛选状态或搜索关键词。"
            action={
              <Button type="button" size="sm" variant="secondary" onClick={onClearFilters}>
                <ListFilter size={14} strokeWidth={1.75} aria-hidden="true" />
                清除筛选
              </Button>
            }
          />
        </div>
      ) : (
        <ul
          className={
            inDrawer ? 'space-y-1.5' : 'max-h-[calc(100svh-19rem)] space-y-1 overflow-y-auto p-2'
          }
          aria-label="受隔离引擎列表"
        >
          {items.map((item) => {
            const stage = recoveryStage(item);
            const selected = item.engine_id === selectedId;
            const online = item.node_state === 'online';
            const hint = recoveryQueueHint(item);

            return (
              <li key={item.engine_id}>
                <button
                  type="button"
                  aria-current={selected ? 'true' : undefined}
                  onClick={() => onSelect(item.engine_id)}
                  className={`flex min-h-14 w-full flex-col gap-1.5 rounded-(--radius-control) border px-3 py-2.5 text-left transition-colors duration-(--duration-fast) ${
                    selected
                      ? 'border-(--table-row-selected-border) bg-(--table-row-selected)'
                      : 'border-transparent bg-transparent hover:border-border-subtle hover:bg-(--table-row-hover)'
                  }`}
                >
                  <div className="flex w-full items-center justify-between gap-2">
                    <span className="flex min-w-0 flex-1 items-center gap-2">
                      <span
                        className={`size-2 shrink-0 rounded-full ${
                          online ? 'bg-success' : 'bg-(--border-strong)'
                        }`}
                        aria-hidden="true"
                      />
                      <span
                        className="truncate text-(length:--text-sm) font-medium text-foreground"
                        title={item.node_name}
                      >
                        {item.node_name}
                      </span>
                    </span>
                    <Badge tone={stage.tone} size="sm" className="shrink-0 tabular-nums">
                      {stage.label}
                    </Badge>
                  </div>

                  <div className="flex w-full items-center justify-between gap-2 pl-4 text-(length:--text-xs) text-text-secondary">
                    <span className="truncate font-mono" title={item.engine_name}>
                      {item.engine_name}
                      {!online ? '（离线）' : ''}
                    </span>
                    <span className="shrink-0 truncate tabular-nums text-text-muted">{hint}</span>
                  </div>
                </button>
              </li>
            );
          })}
        </ul>
      )}

      <div className={inDrawer ? 'pt-3' : 'border-t border-border-subtle p-2.5'}>
        <Pagination
          label="核对引擎分页"
          page={page}
          total={total}
          pageSize={pageSize}
          onPageSizeChange={onPageSizeChange}
          maxPageSize={20}
          busy={loading}
          onPageChange={onPageChange}
        />
      </div>
    </div>
  );
}
