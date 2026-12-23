import {
  ArrowDown,
  ArrowUp,
  ArrowUpToLine,
  FolderTree,
  Globe,
  GripVertical,
  Plus,
  RotateCcw,
  SlidersHorizontal,
  Trash2,
  X,
} from 'lucide-react';
import { Reorder, useDragControls, useReducedMotion } from 'motion/react';
import { type RefObject, useMemo, useState } from 'react';
import type { NodeRecord } from '@/api/nodes';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { DropdownMenu } from '@/components/arc/dropdown-menu/dropdown-menu';
import { Input } from '@/components/arc/input/input';
import { CountryFlag } from '@/components/country-flag';
import EmptyStates from '@/components/empty-states';
import { FilterSearch } from '@/components/mobile-filters';
import { NodeOSIcon } from '@/components/node-os-icon';
import NodeStatus from '@/components/node-status';
import {
  countInvalidDraftNodes,
  type DraftNode,
  MAX_ALIAS_LENGTH,
  MAX_PUBLISHED_NODES,
  matchesDraftSearch,
  moveDraftNode,
  splitNodeCategories,
  validateAlias,
} from '../status-publication';

export interface StatusPublishedEditorProps {
  entries: DraftNode[];
  nodeMap: ReadonlyMap<string, NodeRecord>;
  savedAliasMap: ReadonlyMap<string, string>;
  onlineCount: number;
  disabled: boolean;
  aliasInputRefs: RefObject<Map<string, HTMLInputElement>>;
  onOpenMobilePicker: () => void;
  onFocusFirstInvalid: () => void;
  onUpdateNode: (id: string, patch: Partial<Pick<DraftNode, 'alias'>>) => void;
  onReorderNodes: (nextEntries: DraftNode[]) => void;
  onRemoveNode: (id: string) => void;
  onAddAllOnline: () => void;
  onSortByAlias: () => void;
  onSortOnlineFirst: () => void;
  onSortByGroup: () => void;
  onResetAliases: () => void;
  onClearAll: () => void;
}

const DESKTOP_COLS =
  'sm:grid-cols-[4.25rem_minmax(0,1fr)_minmax(11rem,0.85fr)_5rem] xl:grid-cols-[4.25rem_minmax(0,1fr)_minmax(14rem,0.9fr)_5rem]';

function PublishedRow({
  entry,
  index,
  total,
  node,
  savedAlias,
  disabled,
  canReorder,
  aliasInputRefs,
  onUpdateNode,
  onMove,
  onRemove,
}: {
  entry: DraftNode;
  index: number;
  total: number;
  node: NodeRecord | undefined;
  savedAlias: string | undefined;
  disabled: boolean;
  canReorder: boolean;
  aliasInputRefs: RefObject<Map<string, HTMLInputElement>>;
  onUpdateNode: (id: string, patch: Partial<Pick<DraftNode, 'alias'>>) => void;
  onMove: (fromIndex: number, toIndex: number, label: string) => void;
  onRemove: (id: string, displayLabel: string) => void;
}) {
  const controls = useDragControls();
  const reduced = useReducedMotion();
  const displayLabel = displayNameFor(entry, node);
  const aliasError = validateAlias(entry.alias);
  const { publicGroup, privateGroup, publicTags } = splitNodeCategories(node?.categories);
  const hasCategories = Boolean(publicGroup || privateGroup || publicTags.length > 0);
  const isNew = savedAlias === undefined;
  const isRenamed = !isNew && savedAlias !== entry.alias;
  const canResetAlias = Boolean(node && entry.alias !== node.name);
  const reorderDisabled = !canReorder || total < 2;

  return (
    <Reorder.Item
      value={entry}
      dragListener={false}
      dragControls={controls}
      layout="position"
      transition={{ duration: reduced ? 0 : 0.2, ease: 'easeOut' }}
      whileDrag={
        reduced
          ? undefined
          : {
              boxShadow: 'var(--shadow-floating)',
              zIndex: 10,
            }
      }
      className={`relative grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-start gap-x-2 gap-y-2.5 bg-surface p-3 sm:gap-3 sm:px-3 sm:py-2.5 ${DESKTOP_COLS}`}
    >
      {/* Desktop Col 1: Drag handle + order / Mobile Row 1 Left: order + node identity */}
      <div
        className={`col-start-1 row-start-1 flex min-w-0 sm:min-h-(--control-height-md) sm:items-center ${
          hasCategories ? 'items-start' : 'min-h-9 items-center'
        }`}
      >
        <Button
          type="button"
          size="sm"
          variant="ghost"
          disabled={reorderDisabled}
          className="touch-none cursor-grab px-1.5! active:cursor-grabbing max-sm:hidden!"
          aria-label={`调整 ${displayLabel} 顺序，当前位置 ${index + 1}，使用上下方向键移动`}
          title="拖拽排序，或按上下方向键移动"
          onPointerDown={(event) => {
            if (!reorderDisabled) controls.start(event);
          }}
          onKeyDown={(event) => {
            if (reorderDisabled) return;
            if (event.key === 'ArrowUp' && index > 0) {
              event.preventDefault();
              onMove(index, index - 1, `上移至第 ${index} 位`);
            } else if (event.key === 'ArrowDown' && index < total - 1) {
              event.preventDefault();
              onMove(index, index + 1, `下移至第 ${index + 2} 位`);
            } else if (event.key === 'Home' && index > 0) {
              event.preventDefault();
              onMove(index, 0, '移至第 1 位');
            } else if (event.key === 'End' && index < total - 1) {
              event.preventDefault();
              onMove(index, total - 1, `移至第 ${total} 位`);
            }
          }}
        >
          <GripVertical size={15} strokeWidth={1.75} aria-hidden="true" />
          <span className="text-(length:--text-xs) tabular-nums">{index + 1}</span>
        </Button>

        <div
          className={`flex min-w-0 flex-1 gap-2 sm:hidden ${
            hasCategories ? 'items-start' : 'items-center'
          }`}
        >
          <span
            className={`inline-flex h-6 min-w-6 shrink-0 items-center justify-center rounded-(--tooltip-radius) bg-surface-muted px-1.5 text-(length:--text-xs) font-medium text-foreground tabular-nums ${
              hasCategories ? 'mt-0.5' : ''
            }`}
          >
            {index + 1}
          </span>
          <NodeIdentity
            entry={entry}
            node={node}
            isNew={isNew}
            isRenamed={isRenamed}
            publicGroup={publicGroup}
            privateGroup={privateGroup}
            publicTags={publicTags}
          />
        </div>
      </div>

      {/* Desktop Col 2: Node identity */}
      <div
        className={`hidden min-w-0 sm:col-start-2 sm:row-start-1 ${
          hasCategories
            ? 'sm:block sm:pt-1'
            : 'sm:flex sm:min-h-(--control-height-md) sm:items-center'
        }`}
      >
        <NodeIdentity
          entry={entry}
          node={node}
          isNew={isNew}
          isRenamed={isRenamed}
          publicGroup={publicGroup}
          privateGroup={privateGroup}
          publicTags={publicTags}
        />
      </div>

      {/* Mobile Row 2 / Desktop Col 3: Public alias input */}
      <div className="col-span-2 row-start-2 flex min-w-0 items-start gap-1.5 sm:col-span-1 sm:col-start-3 sm:row-start-1">
        <div className="min-w-0 flex-1">
          <Input
            ref={(el) => {
              if (el) aliasInputRefs.current.set(entry.id, el);
              else aliasInputRefs.current.delete(entry.id);
            }}
            hideLabel
            label={`${node?.name ?? entry.id} 公开别名`}
            placeholder="输入公开别名"
            maxLength={MAX_ALIAS_LENGTH}
            value={entry.alias}
            error={aliasError || undefined}
            disabled={disabled}
            onChange={(event) => onUpdateNode(entry.id, { alias: event.target.value })}
            onBlur={(event) => {
              const trimmed = event.target.value.trim();
              if (trimmed && trimmed !== event.target.value) {
                onUpdateNode(entry.id, { alias: trimmed });
              }
            }}
          />
        </div>
        {canResetAlias && (
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="mt-0.5 size-9! shrink-0 p-0!"
            title={`恢复为节点原名 ${node?.name}`}
            aria-label={`将 ${displayLabel} 的别名恢复为原名`}
            disabled={disabled}
            onClick={() => {
              if (node) onUpdateNode(entry.id, { alias: node.name });
            }}
          >
            <RotateCcw size={14} strokeWidth={1.75} aria-hidden="true" />
          </Button>
        )}
      </div>

      {/* Mobile Row 1 Right / Desktop Col 4: Actions */}
      <div className="col-start-2 row-start-1 flex shrink-0 items-center justify-end gap-1 sm:col-start-4 sm:row-start-1 sm:min-h-(--control-height-md)">
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="size-9! p-0! sm:hidden!"
          aria-label={`上移 ${displayLabel}`}
          disabled={reorderDisabled || index === 0}
          onClick={() => onMove(index, index - 1, `上移至第 ${index} 位`)}
        >
          <ArrowUp size={15} strokeWidth={1.75} aria-hidden="true" />
        </Button>
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="size-9! p-0! sm:hidden!"
          aria-label={`下移 ${displayLabel}`}
          disabled={reorderDisabled || index === total - 1}
          onClick={() => onMove(index, index + 1, `下移至第 ${index + 2} 位`)}
        >
          <ArrowDown size={15} strokeWidth={1.75} aria-hidden="true" />
        </Button>
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="size-9! p-0! max-sm:hidden!"
          title="移至首位"
          aria-label={`将 ${displayLabel} 移至首位`}
          disabled={reorderDisabled || index === 0}
          onClick={() => onMove(index, 0, '移至第 1 位')}
        >
          <ArrowUpToLine size={15} strokeWidth={1.75} aria-hidden="true" />
        </Button>
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="size-9! p-0!"
          title="移除"
          aria-label={`移除 ${displayLabel}`}
          disabled={disabled}
          onClick={() => onRemove(entry.id, displayLabel)}
        >
          <X size={16} strokeWidth={1.75} aria-hidden="true" />
        </Button>
      </div>
    </Reorder.Item>
  );
}

function NodeIdentity({
  entry,
  node,
  isNew,
  isRenamed,
  publicGroup,
  privateGroup,
  publicTags,
}: {
  entry: DraftNode;
  node: NodeRecord | undefined;
  isNew: boolean;
  isRenamed: boolean;
  publicGroup?: { id: string; name: string };
  privateGroup?: { id: string; name: string };
  publicTags: { id: string; name: string }[];
}) {
  return (
    <div className="min-w-0 flex-1 space-y-1">
      <div className="flex flex-wrap items-center gap-1.5">
        <CountryFlag code={node?.location?.country_code} standalone />
        <NodeOSIcon os={node?.inventory?.os_name || node?.os || ''} />
        <span
          className="min-w-0 truncate font-medium text-foreground"
          title={node?.name ?? entry.id}
        >
          {node?.name ?? entry.id}
        </span>
        <span className="shrink-0 text-(length:--text-xs)">
          {node ? (
            <NodeStatus state={node.state} showLastSeen={false} />
          ) : (
            <Badge tone="warning" size="sm">
              已删除
            </Badge>
          )}
        </span>
        {isNew && (
          <Badge tone="info" size="sm">
            新增
          </Badge>
        )}
        {isRenamed && (
          <Badge tone="neutral" size="sm">
            已改名
          </Badge>
        )}
      </div>

      {(publicGroup || privateGroup || publicTags.length > 0) && (
        <div className="flex flex-wrap items-center gap-1.5 text-(length:--text-xs)">
          {publicGroup && (
            <Badge
              tone="neutral"
              outline
              size="sm"
              icon={
                <Globe size={11} strokeWidth={1.75} className="text-success" aria-hidden="true" />
              }
            >
              {publicGroup.name}
            </Badge>
          )}
          {publicTags.slice(0, 2).map((tag) => (
            <Badge key={tag.id} size="sm">
              {tag.name}
            </Badge>
          ))}
          {publicTags.length > 2 && (
            <span className="text-text-secondary tabular-nums">+{publicTags.length - 2}</span>
          )}
          {!publicGroup && privateGroup && (
            <span className="text-text-muted">分组「{privateGroup.name}」未公开</span>
          )}
        </div>
      )}
    </div>
  );
}

export default function StatusPublishedEditor({
  entries,
  nodeMap,
  savedAliasMap,
  onlineCount,
  disabled,
  aliasInputRefs,
  onOpenMobilePicker,
  onFocusFirstInvalid,
  onUpdateNode,
  onReorderNodes,
  onRemoveNode,
  onAddAllOnline,
  onSortByAlias,
  onSortOnlineFirst,
  onSortByGroup,
  onResetAliases,
  onClearAll,
}: StatusPublishedEditorProps) {
  const [listQuery, setListQuery] = useState('');
  const [announcement, setAnnouncement] = useState('');

  const invalidCount = countInvalidDraftNodes(entries);
  const filtering = listQuery.trim().length > 0;
  const canReorder = !disabled && !filtering;

  const visibleRows = useMemo(() => {
    return entries
      .map((entry, index) => ({ entry, index }))
      .filter(({ entry }) => matchesDraftSearch(entry, nodeMap.get(entry.id), listQuery));
  }, [entries, nodeMap, listQuery]);

  function handleMove(fromIndex: number, toIndex: number, label: string) {
    const moved = entries[fromIndex];
    if (!moved) return;
    onReorderNodes(moveDraftNode(entries, fromIndex, toIndex));
    setAnnouncement(`已将 ${displayNameFor(moved, nodeMap.get(moved.id))}${label}`);
  }

  function handleRemove(id: string, displayLabel: string) {
    onRemoveNode(id);
    setAnnouncement(`已将 ${displayLabel} 从公开列表移除`);
  }

  return (
    <section className="v-card min-w-0 space-y-4" aria-label="已选节点编排">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <h3 className="text-(length:--text-base) font-medium text-foreground">
            展示顺序与公开别名
          </h3>
          <span className="text-(length:--text-xs) text-text-secondary tabular-nums">
            {entries.length} / {MAX_PUBLISHED_NODES}
          </span>
          {invalidCount > 0 && (
            <button
              type="button"
              onClick={onFocusFirstInvalid}
              className="inline-flex cursor-pointer items-center rounded-full"
            >
              <Badge tone="danger" size="sm">
                {invalidCount} 项待修正
              </Badge>
            </button>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Button
            type="button"
            variant="secondary"
            size="sm"
            className="lg:hidden!"
            disabled={disabled}
            onClick={onOpenMobilePicker}
          >
            <Plus size={15} strokeWidth={1.75} aria-hidden="true" />
            <span>选择节点</span>
          </Button>

          {entries.length > 0 && (
            <DropdownMenu
              label="整理列表"
              icon={<SlidersHorizontal size={15} strokeWidth={1.75} aria-hidden="true" />}
              items={[
                {
                  label: '按公开别名排序',
                  disabled: disabled || entries.length < 2,
                  onSelect: onSortByAlias,
                },
                {
                  label: '在线节点排前',
                  disabled: disabled || entries.length < 2,
                  onSelect: onSortOnlineFirst,
                },
                {
                  label: '按分组归类排序',
                  icon: <FolderTree size={14} strokeWidth={1.75} aria-hidden="true" />,
                  disabled: disabled || entries.length < 2,
                  onSelect: onSortByGroup,
                },
                {
                  label: '恢复全部节点原名',
                  icon: <RotateCcw size={14} strokeWidth={1.75} aria-hidden="true" />,
                  disabled,
                  onSelect: onResetAliases,
                },
                {
                  label: '清空已选列表',
                  icon: <Trash2 size={14} strokeWidth={1.75} aria-hidden="true" />,
                  destructive: true,
                  separatorBefore: true,
                  disabled,
                  onSelect: onClearAll,
                },
              ]}
            />
          )}
        </div>
      </div>

      {entries.length >= 6 && (
        <div className="flex flex-wrap items-center gap-3">
          <div className="min-w-0 flex-1 sm:max-w-xs">
            <FilterSearch
              compactPlaceholder="已选节点或别名"
              hideLabel
              label="在已选节点中搜索"
              placeholder="筛选已选节点或别名"
              disabled={disabled}
              value={listQuery}
              onValueChange={setListQuery}
            />
          </div>
          {filtering && (
            <p className="text-(length:--text-xs) text-text-secondary tabular-nums">
              显示 {visibleRows.length} / {entries.length} 台，筛选时暂停排序
            </p>
          )}
        </div>
      )}

      {entries.length === 0 ? (
        <EmptyStates
          headingLevel={3}
          compact
          variant="empty"
          title="尚未选择公开节点"
          description="从节点库勾选要展示的节点，至少选择 1 台后可发布公开状态页。"
          action={
            <div className="flex flex-wrap items-center justify-center gap-2">
              <Button
                type="button"
                variant="secondary"
                className="lg:hidden!"
                disabled={disabled}
                onClick={onOpenMobilePicker}
              >
                <Plus size={16} strokeWidth={1.75} aria-hidden="true" />
                选择节点
              </Button>
              {onlineCount > 0 && (
                <Button
                  type="button"
                  variant="secondary"
                  disabled={disabled}
                  onClick={onAddAllOnline}
                >
                  <Plus size={16} strokeWidth={1.75} aria-hidden="true" />
                  添加全部在线节点 ({Math.min(onlineCount, MAX_PUBLISHED_NODES)})
                </Button>
              )}
            </div>
          }
        />
      ) : visibleRows.length === 0 ? (
        <EmptyStates
          headingLevel={3}
          compact
          variant="no-results"
          title="没有匹配的已选节点"
          action={
            <Button type="button" variant="secondary" size="sm" onClick={() => setListQuery('')}>
              清除搜索
            </Button>
          }
        />
      ) : (
        <div className="overflow-hidden rounded-(--radius-control) border-[1px] border-border bg-surface">
          <div
            aria-hidden="true"
            className={`hidden items-center gap-3 border-b-[1px] border-border bg-surface-muted/60 px-3 py-2 text-(length:--text-xs) font-medium text-text-secondary sm:grid ${DESKTOP_COLS}`}
          >
            <span>顺序</span>
            <span>节点与公开分类</span>
            <span>公开别名</span>
            <span className="text-right">操作</span>
          </div>

          <Reorder.Group
            axis="y"
            values={entries}
            onReorder={(sorted) => {
              if (!disabled && !filtering) onReorderNodes(sorted);
            }}
            aria-label="已选公开节点顺序"
            className="divide-y-[1px] divide-border"
          >
            {visibleRows.map(({ entry, index }) => (
              <PublishedRow
                key={entry.id}
                entry={entry}
                index={index}
                total={entries.length}
                node={nodeMap.get(entry.id)}
                savedAlias={savedAliasMap.get(entry.id)}
                disabled={disabled}
                canReorder={canReorder}
                aliasInputRefs={aliasInputRefs}
                onUpdateNode={onUpdateNode}
                onMove={handleMove}
                onRemove={handleRemove}
              />
            ))}
          </Reorder.Group>
        </div>
      )}

      <p className="text-(length:--text-xs) text-text-secondary">
        公开状态页自动脱敏真实
        IP、原始探针目标与未公开分组；分类可见性请在节点页「分组与标签」中设置。
      </p>

      <p className="sr-only" role="status" aria-live="polite">
        {announcement}
      </p>
    </section>
  );
}

function displayNameFor(entry: DraftNode, node: NodeRecord | undefined): string {
  return entry.alias.trim() || node?.name || entry.id;
}
