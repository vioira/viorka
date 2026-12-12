import { Globe, Minus, Plus } from 'lucide-react';
import { useId, useMemo, useState } from 'react';
import { type NodeRecord, nodeKind, nodeRegion } from '@/api/nodes';
import { Button } from '@/components/arc/button/button';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import { Select } from '@/components/arc/select/select';
import { CountryFlag } from '@/components/country-flag';
import EmptyStates from '@/components/empty-states';
import { FilterSearch } from '@/components/mobile-filters';
import NodeStatus from '@/components/node-status';
import {
  collectPoolGroups,
  MAX_PUBLISHED_NODES,
  matchesPoolFilter,
  type PoolFilter,
  splitNodeCategories,
} from '../status-publication';

export interface StatusNodePoolProps {
  nodes: NodeRecord[];
  selectedIds: ReadonlySet<string>;
  disabled: boolean;
  listMaxHeightClass?: string;
  onToggleNode: (node: NodeRecord, checked: boolean) => void;
  onAddNodes: (nodes: NodeRecord[]) => void;
  onRemoveNodes: (ids: string[]) => void;
}

export default function StatusNodePool({
  nodes,
  selectedIds,
  disabled,
  listMaxHeightClass = 'max-h-[calc(100svh-24rem)]',
  onToggleNode,
  onAddNodes,
  onRemoveNodes,
}: StatusNodePoolProps) {
  const idPrefix = useId();
  const [query, setQuery] = useState('');
  const [filter, setFilter] = useState<PoolFilter>('all');
  const [groupFilter, setGroupFilter] = useState('all');

  const { groups, ungroupedCount } = useMemo(() => collectPoolGroups(nodes), [nodes]);

  const groupOptions = useMemo(() => {
    const opts = [{ value: 'all', label: `全部分组 (${nodes.length})` }];
    for (const group of groups) {
      opts.push({
        value: group.id,
        label: `${group.name}${group.shared ? '' : '（未公开）'} (${group.count})`,
      });
    }
    if (ungroupedCount > 0) {
      opts.push({ value: 'ungrouped', label: `未分组 (${ungroupedCount})` });
    }
    return opts;
  }, [groups, nodes.length, ungroupedCount]);

  const activeGroupFilter = useMemo(() => {
    if (groupFilter === 'all') return 'all';
    if (groupFilter === 'ungrouped') return ungroupedCount > 0 ? 'ungrouped' : 'all';
    return groups.some((group) => group.id === groupFilter) ? groupFilter : 'all';
  }, [groupFilter, groups, ungroupedCount]);

  const filteredNodes = useMemo(
    () =>
      nodes.filter((node) =>
        matchesPoolFilter(node, query, filter, selectedIds, activeGroupFilter),
      ),
    [nodes, query, filter, selectedIds, activeGroupFilter],
  );

  const addableFiltered = useMemo(
    () => filteredNodes.filter((node) => !selectedIds.has(node.id)),
    [filteredNodes, selectedIds],
  );

  const removableFiltered = useMemo(
    () => filteredNodes.filter((node) => selectedIds.has(node.id)),
    [filteredNodes, selectedIds],
  );

  const atLimit = selectedIds.size >= MAX_PUBLISHED_NODES;
  const hasFilter = query.trim().length > 0 || filter !== 'all' || activeGroupFilter !== 'all';

  return (
    <div className="min-w-0 space-y-3">
      <FilterSearch
        compactPlaceholder="名称、地区或分组"
        hideLabel
        label="搜索可选节点"
        placeholder="搜索名称、地区或分组"
        disabled={disabled || nodes.length === 0}
        value={query}
        onValueChange={setQuery}
      />

      <div className="flex flex-wrap items-center gap-2">
        <SegmentedControl
          label="节点池筛选"
          value={filter}
          onValueChange={(value) => setFilter(value as PoolFilter)}
          options={[
            { value: 'all', label: '全部' },
            { value: 'unselected', label: '未选' },
            { value: 'online', label: '在线' },
          ]}
        />
      </div>

      {groups.length > 0 && (
        <Select
          hideLabel
          label="按分组筛选节点"
          value={activeGroupFilter}
          disabled={disabled || nodes.length === 0}
          options={groupOptions}
          onValueChange={setGroupFilter}
        />
      )}

      {nodes.length > 0 && (
        <div className="flex items-center justify-between gap-2 text-(length:--text-xs) text-text-secondary">
          <span className="tabular-nums">
            {hasFilter ? `匹配 ${filteredNodes.length} 台` : `共 ${nodes.length} 台节点`}
          </span>
          {addableFiltered.length > 0 ? (
            <Button
              type="button"
              variant="secondary"
              size="sm"
              disabled={disabled || atLimit}
              onClick={() => onAddNodes(addableFiltered)}
            >
              <Plus size={14} strokeWidth={1.75} aria-hidden="true" />
              <span className="tabular-nums">加入全部 ({addableFiltered.length})</span>
            </Button>
          ) : removableFiltered.length > 0 ? (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              disabled={disabled}
              onClick={() => onRemoveNodes(removableFiltered.map((node) => node.id))}
            >
              <Minus size={14} strokeWidth={1.75} aria-hidden="true" />
              <span className="tabular-nums">移除已选 ({removableFiltered.length})</span>
            </Button>
          ) : null}
        </div>
      )}

      {nodes.length === 0 ? (
        <EmptyStates
          headingLevel={3}
          compact
          variant="empty"
          title="暂无可用节点"
          description="请先在节点页添加并注册节点。"
        />
      ) : filteredNodes.length === 0 ? (
        <div className="space-y-3 rounded-(--radius-control) border-[1px] border-border-subtle bg-surface-raised p-6 text-center">
          <p className="text-(length:--text-xs) text-text-secondary">没有符合筛选条件的节点。</p>
          {hasFilter && (
            <Button
              type="button"
              variant="secondary"
              size="sm"
              onClick={() => {
                setQuery('');
                setFilter('all');
                setGroupFilter('all');
              }}
            >
              清除筛选
            </Button>
          )}
        </div>
      ) : (
        <ul
          aria-label="可选节点列表"
          className={`space-y-1.5 overflow-y-auto overscroll-contain pr-0.5 ${listMaxHeightClass}`}
        >
          {filteredNodes.map((node) => {
            const checked = selectedIds.has(node.id);
            const rowDisabled = disabled || (!checked && atLimit);
            const checkboxId = `${idPrefix}-${node.id}`;
            const { publicGroup, privateGroup } = splitNodeCategories(node.categories);
            const region = nodeRegion(node.location);
            return (
              <li
                key={node.id}
                data-selected={checked ? 'true' : 'false'}
                className={`flex items-center gap-3 rounded-(--radius-control) border-[1px] px-3 py-2.5 transition-colors duration-150 ${
                  checked
                    ? 'border-(--table-row-selected-border) bg-(--table-row-selected)'
                    : 'border-border-subtle bg-(--table-row-background) hover:border-border hover:bg-(--table-row-hover)'
                }`}
              >
                <Checkbox
                  id={checkboxId}
                  checked={checked}
                  disabled={rowDisabled}
                  aria-label={checked ? `取消选择 ${node.name}` : `选择 ${node.name}`}
                  onCheckedChange={(next) => onToggleNode(node, next === true)}
                />
                <label
                  htmlFor={checkboxId}
                  className={`min-w-0 flex-1 space-y-1 ${
                    rowDisabled ? 'cursor-not-allowed opacity-60' : 'cursor-pointer'
                  }`}
                >
                  <div className="flex items-center justify-between gap-2">
                    <span className="flex min-w-0 items-center gap-1.5">
                      <CountryFlag code={node.location?.country_code} />
                      <span className="truncate font-medium text-foreground">{node.name}</span>
                    </span>
                    <span className="shrink-0 text-(length:--text-xs)">
                      <NodeStatus state={node.state} showLastSeen={false} />
                    </span>
                  </div>
                  <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-(length:--text-xs) text-text-secondary">
                    <span>{region}</span>
                    <span>{nodeKind(node.kind)}</span>
                    {publicGroup ? (
                      <span className="inline-flex items-center gap-1 text-foreground">
                        <Globe
                          size={12}
                          strokeWidth={1.75}
                          className="text-success"
                          aria-hidden="true"
                        />
                        <span>{publicGroup.name}</span>
                      </span>
                    ) : privateGroup ? (
                      <span className="text-text-muted">{privateGroup.name}（未公开）</span>
                    ) : null}
                  </div>
                </label>
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}
