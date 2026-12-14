import { Folder, Globe, RefreshCw, Tag, Trash2, X } from 'lucide-react';
import { AnimatePresence, motion, useReducedMotion } from 'motion/react';
import { useEffect, useMemo, useRef, useState } from 'react';
import type { Session } from '@/api/auth';
import { ApiError } from '@/api/client';
import {
  type BatchDeleteNodeFailure,
  batchDeleteNodes,
  canRetireOfflineNode,
  type NodeRecord,
  nodeState,
} from '@/api/nodes';
import { type Catalog, readCatalog } from '@/api/public-status';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { Dialog, DialogClose, DialogContent, DialogTrigger } from '@/components/arc/dialog/dialog';
import { motionTokens } from '@/components/arc/lib/motion-tokens';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/arc/popover/popover';
import { SearchField } from '@/components/arc/search-field/search-field';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { Tooltip } from '@/components/arc/tooltip/tooltip';
import { NodeRemovalNotice } from '@/components/node-removal-notice';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import {
  applyCategoryOperations,
  buildCategorySteps,
  computeTriStateTags,
  PartialCategoryApplyError,
  type TriStateValue,
} from './category-mutations';

export function BatchCategoryBar({
  open = true,
  session,
  selectedNodes,
  filteredCount,
  catalog,
  onCatalogChange,
  onSelectAllFiltered,
  onClearSelection,
  onExitBatchMode,
  onChange,
  onDeleted,
}: {
  open?: boolean;
  session: Session;
  selectedNodes: NodeRecord[];
  filteredCount: number;
  catalog: Catalog | null;
  onCatalogChange: (catalog: Catalog) => void;
  onSelectAllFiltered: () => void;
  onClearSelection: () => void;
  onExitBatchMode?: () => void;
  onChange: () => void;
  onDeleted?: (deletedIds: string[], hasFailures: boolean) => void;
}) {
  const [groupOpen, setGroupOpen] = useState(false);
  const [tagOpen, setTagOpen] = useState(false);
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [lastResult, setLastResult] = useState<{
    deletedCount: number;
    failed: Array<BatchDeleteNodeFailure & { name: string }>;
  } | null>(null);
  const [retirement, setRetirement] = useState<{ nodes: NodeRecord[]; confirmed: boolean } | null>(
    null,
  );
  const [busy, setBusy] = useState(false);
  const cancelDeleteRef = useRef<HTMLButtonElement>(null);
  const reducedMotion = useReducedMotion() ?? false;
  const { toast, dismiss } = useToastStack();
  const [, reportError] = useToastFeedback('error', 'batch-node-classification');
  const [, reportSuccess] = useToastFeedback('success');

  const groups = useMemo(() => (catalog?.items ?? []).filter((c) => c.kind === 'group'), [catalog]);
  const tags = useMemo(() => (catalog?.items ?? []).filter((c) => c.kind === 'tag'), [catalog]);
  const deleteResult = retirement ? null : lastResult;
  const reviewingRetry = !!retirement && !!lastResult;
  const targets = retirement?.nodes ?? selectedNodes;
  const onlineSelectedCount = targets.filter((n) => n.state === 'online').length;
  const offlineIds = new Set(selectedNodes.filter(canRetireOfflineNode).map((node) => node.id));
  const retryIds = new Set(
    deleteResult?.failed
      .filter(({ code }) => code === 'node_in_use' || code === 'node_tasks_active')
      .map(({ id }) => id),
  );
  const retryTargets = selectedNodes.filter(({ id }) => retryIds.has(id) && offlineIds.has(id));
  const staleSelection = !!retirement && targets.some(({ id }) => !offlineIds.has(id));
  const deletionBlocked =
    busy || !targets.length || staleSelection || retirement?.confirmed === false;

  useEffect(() => {
    if (deleteOpen && !busy && (deleteResult || reviewingRetry)) cancelDeleteRef.current?.focus();
  }, [deleteOpen, busy, deleteResult, reviewingRetry]);

  useEffect(() => {
    if (!open) {
      setGroupOpen(false);
      setTagOpen(false);
      setDeleteOpen(false);
      setLastResult(null);
      setRetirement(null);
    }
  }, [open]);

  useEffect(() => {
    if (!open || !onExitBatchMode || groupOpen || tagOpen || deleteOpen || busy) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      const target = event.target instanceof HTMLElement ? event.target : null;
      if (target?.closest('input, textarea, select, [contenteditable="true"], [role="dialog"]')) {
        return;
      }
      event.preventDefault();
      onExitBatchMode();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, onExitBatchMode, groupOpen, tagOpen, deleteOpen, busy]);

  async function ensureCatalog(): Promise<Catalog> {
    if (catalog) return catalog;
    const next = await readCatalog();
    onCatalogChange(next);
    return next;
  }

  async function assignBatchGroup(targetGroupId: string) {
    if (busy || !selectedNodes.length) return;
    setBusy(true);
    reportError('');
    try {
      const activeCatalog = await ensureCatalog();
      const nextRev = await applyCategoryOperations({
        revision: activeCatalog.revision,
        nodeIds: selectedNodes.map((n) => n.id),
        steps: [{ action: 'group', category: targetGroupId }],
        csrfToken: session.csrf_token,
      });
      onCatalogChange({ ...activeCatalog, revision: nextRev });
      onChange();
      setGroupOpen(false);
      const groupName = targetGroupId
        ? (activeCatalog.items.find((c) => c.id === targetGroupId)?.name ?? '目标分组')
        : '未分组';
      reportSuccess(`已将 ${selectedNodes.length} 台节点设为“${groupName}”。`);
    } catch (cause) {
      if (cause instanceof ApiError && cause.status === 409) {
        toast({
          id: 'batch-cat-conflict',
          type: 'error',
          title: '分类目录版本已变更',
          description: cause.message,
          action: {
            label: '刷新目录',
            icon: RefreshCw,
            onClick: () => {
              void readCatalog()
                .then(onCatalogChange)
                .catch(() => {});
            },
          },
        });
      } else {
        reportError(cause instanceof Error ? cause.message : '批量分配分组失败。');
      }
    } finally {
      setBusy(false);
    }
  }

  async function handleBatchDelete() {
    if (deletionBlocked) return;
    dismiss('batch-delete-nodes-error');
    setBusy(true);
    const nameById = new Map(targets.map((n) => [n.id, n.name || n.id]));
    try {
      const result = await batchDeleteNodes([...nameById.keys()], session, {
        retireOffline: retirement?.confirmed,
      });
      // An offline retry applies only to the reviewed subset of a mixed batch.
      const failed = [
        ...(lastResult?.failed.filter((item) => !nameById.has(item.id)) ?? []),
        ...result.failed.map((item) => ({ ...item, name: nameById.get(item.id) ?? item.id })),
      ];
      const deletedCount = (lastResult?.deletedCount ?? 0) + result.deleted_ids.length;
      setRetirement(null);
      if (
        result.deleted_ids.length > 0 ||
        result.failed.some((item) => item.code === 'not_found')
      ) {
        onChange();
      }
      if (failed.length === 0) {
        setDeleteOpen(false);
        setLastResult(null);
        if (onDeleted) {
          onDeleted(result.deleted_ids, false);
        } else {
          onClearSelection();
        }
        toast({
          type: 'success',
          title: `已删除 ${deletedCount} 台节点`,
          description: '节点已从面板移除，远端服务可能仍在运行。',
        });
        return;
      }
      onDeleted?.(result.deleted_ids, true);
      setLastResult({ deletedCount, failed });
      if (result.deleted_ids.length > 0) {
        toast({
          id: 'batch-delete-nodes-partial',
          type: 'warning',
          title: `已删除 ${deletedCount} 台节点，${failed.length} 台未能删除`,
          description: '请在弹窗中查看未删除节点及原因。',
        });
      } else {
        toast({
          id: 'batch-delete-nodes-failed',
          type: 'error',
          title: `未能删除所选的 ${result.failed.length} 台节点`,
          description: '请在弹窗中查看具体原因。',
        });
      }
    } catch (cause) {
      if (cause instanceof Error && cause.name === 'AbortError') return;
      toast({
        id: 'batch-delete-nodes-error',
        type: 'error',
        title: '未能确认批量删除结果',
        description: cause instanceof Error ? cause.message : '请刷新节点后重试。',
      });
    } finally {
      setBusy(false);
    }
  }

  const noneSelected = selectedNodes.length === 0;

  return (
    <AnimatePresence>
      {open && (
        <div className="pointer-events-none fixed inset-x-0 bottom-[calc(var(--mobile-dock-offset,0px)+0.75rem)] z-20 flex justify-center px-3 sm:px-6 lg:bottom-5 lg:left-23">
          <motion.div
            key="batch-category-bar"
            role="region"
            aria-label="批量节点操作"
            initial={reducedMotion ? { opacity: 0 } : { opacity: 0, y: 16 }}
            animate={reducedMotion ? { opacity: 1 } : { opacity: 1, y: 0 }}
            exit={
              reducedMotion
                ? { opacity: 0, transition: { duration: motionTokens.duration.instant } }
                : {
                    opacity: 0,
                    y: 12,
                    transition: {
                      duration: motionTokens.duration.fast,
                      ease: [...motionTokens.ease.exit],
                    },
                  }
            }
            transition={
              reducedMotion
                ? { duration: motionTokens.duration.instant }
                : {
                    duration: motionTokens.duration.standard,
                    ease: [...motionTokens.ease.enter],
                  }
            }
            className="pointer-events-auto flex w-full max-w-lg flex-col gap-2.5 rounded-(--radius-panel) border-[1px] border-border-strong bg-surface-raised/95 px-3.5 py-2.5 shadow-(--shadow-floating) supports-backdrop-filter:backdrop-blur-md sm:w-auto sm:max-w-full sm:flex-row sm:flex-wrap sm:items-center sm:gap-3 sm:px-4"
          >
            <div className="flex min-w-0 items-center justify-between gap-2 sm:justify-start">
              <div className="flex min-w-0 flex-wrap items-center gap-1.5 sm:gap-2">
                <span
                  className={`inline-flex shrink-0 items-center rounded-(--radius-pill) border-[1px] px-2.5 py-0.5 text-(length:--text-xs) font-medium tabular-nums ${
                    noneSelected
                      ? 'border-border bg-surface-muted text-text-secondary'
                      : 'border-(--table-row-selected-border) bg-(--accent-subtle) text-foreground'
                  }`}
                >
                  已选 {selectedNodes.length} 台
                </span>
                {noneSelected && (
                  <span className="truncate text-(length:--text-xs) text-text-secondary">
                    点击卡片勾选
                  </span>
                )}
                {selectedNodes.length < filteredCount && (
                  <Button variant="ghost" size="sm" disabled={busy} onClick={onSelectAllFiltered}>
                    <span className="tabular-nums">全选 ({filteredCount})</span>
                  </Button>
                )}
                {selectedNodes.length > 0 && (
                  <Button variant="ghost" size="sm" disabled={busy} onClick={onClearSelection}>
                    清空
                  </Button>
                )}
              </div>

              {onExitBatchMode && (
                <Button
                  variant="ghost"
                  size="sm"
                  disabled={busy}
                  aria-label="退出批量选择"
                  onClick={onExitBatchMode}
                  className="shrink-0 sm:hidden!"
                >
                  <X size={16} strokeWidth={1.75} aria-hidden="true" />
                </Button>
              )}
            </div>

            <span aria-hidden="true" className="hidden h-5 w-px shrink-0 bg-border sm:block" />

            <div className="grid grid-cols-2 items-center gap-2 sm:flex sm:shrink-0">
              <Popover open={groupOpen} onOpenChange={setGroupOpen}>
                <PopoverTrigger asChild>
                  <Button
                    variant="secondary"
                    size="sm"
                    disabled={busy || noneSelected}
                    className="w-full sm:w-auto"
                  >
                    <Folder size={15} strokeWidth={1.75} aria-hidden="true" />
                    分配分组
                  </Button>
                </PopoverTrigger>
                <PopoverContent
                  side="top"
                  sideOffset={8}
                  align="center"
                  collisionPadding={12}
                  className="w-[min(16rem,calc(100vw-24px))] p-2!"
                >
                  <div className="space-y-1">
                    <p className="px-2 py-1 text-(length:--text-xs) font-medium text-text-secondary tabular-nums">
                      移动所选 {selectedNodes.length} 台节点到
                    </p>
                    <button
                      type="button"
                      disabled={busy}
                      onClick={() => void assignBatchGroup('')}
                      className="flex w-full items-center justify-between rounded-(--radius-control) px-2.5 py-2 text-left text-(length:--text-xs) text-text-secondary hover:bg-surface-muted disabled:opacity-50"
                    >
                      <span>设为未分组</span>
                    </button>
                    <div className="my-1 border-t-[1px] border-border-subtle" />
                    <div className="max-h-56 space-y-0.5 overflow-y-auto">
                      {groups.length === 0 ? (
                        <p className="px-2.5 py-2 text-(length:--text-xs) text-text-secondary">
                          暂无可用分组，请先在“分组与标签”中创建。
                        </p>
                      ) : (
                        groups.map((g) => (
                          <button
                            key={g.id}
                            type="button"
                            disabled={busy}
                            onClick={() => void assignBatchGroup(g.id)}
                            className="flex w-full items-center justify-between gap-2 rounded-(--radius-control) px-2.5 py-2 text-left text-(length:--text-xs) text-foreground hover:bg-surface-muted disabled:opacity-50"
                          >
                            <span className="truncate">{g.name}</span>
                            {g.shared && (
                              <Globe
                                size={13}
                                className="shrink-0 text-success"
                                aria-label="公开展示"
                              />
                            )}
                          </button>
                        ))
                      )}
                    </div>
                  </div>
                </PopoverContent>
              </Popover>

              <Popover open={tagOpen} onOpenChange={setTagOpen}>
                <PopoverTrigger asChild>
                  <Button
                    variant="primary"
                    size="sm"
                    disabled={busy || noneSelected}
                    className="w-full sm:w-auto"
                  >
                    <Tag size={15} strokeWidth={1.75} aria-hidden="true" />
                    管理标签
                  </Button>
                </PopoverTrigger>
                <PopoverContent
                  side="top"
                  sideOffset={8}
                  align="center"
                  collisionPadding={12}
                  className="w-[min(22rem,calc(100vw-24px))] p-0!"
                >
                  {tagOpen && (
                    <BatchTagsEditor
                      session={session}
                      selectedNodes={selectedNodes}
                      tags={tags}
                      catalog={catalog}
                      onCatalogChange={onCatalogChange}
                      onChange={onChange}
                      onClose={() => setTagOpen(false)}
                    />
                  )}
                </PopoverContent>
              </Popover>

              <span aria-hidden="true" className="hidden h-5 w-px shrink-0 bg-border sm:block" />

              <Dialog
                open={deleteOpen}
                onOpenChange={(nextOpen) => {
                  if (busy) return;
                  setDeleteOpen(nextOpen);
                  if (!nextOpen) {
                    setLastResult(null);
                    setRetirement(null);
                  }
                }}
              >
                <DialogTrigger asChild>
                  <Button
                    variant="danger"
                    size="sm"
                    disabled={busy || noneSelected}
                    className="col-span-2 w-full sm:col-span-1 sm:w-auto"
                  >
                    <Trash2 size={15} strokeWidth={1.75} aria-hidden="true" />
                    删除节点
                  </Button>
                </DialogTrigger>
                <DialogContent
                  className="tabular-nums [&_button]:border-text-muted!"
                  title={
                    deleteResult
                      ? deleteResult.deletedCount > 0
                        ? '部分节点未能移除'
                        : '未能移除所选节点'
                      : retirement
                        ? '移除节点及关联服务'
                        : '批量移除节点资产'
                  }
                  description={
                    deleteResult
                      ? deleteResult.deletedCount > 0
                        ? `已删除 ${deleteResult.deletedCount} 台节点，以下 ${deleteResult.failed.length} 台节点未删除。`
                        : `以下 ${deleteResult.failed.length} 台节点未删除。`
                      : `确认从面板移除以下 ${targets.length} 台节点？此操作无法撤销。`
                  }
                  onOpenAutoFocus={(event) => {
                    if (!deleteResult) {
                      event.preventDefault();
                      cancelDeleteRef.current?.focus();
                    }
                  }}
                  footer={
                    deleteResult ? (
                      <>
                        <DialogClose asChild>
                          <Button
                            ref={cancelDeleteRef}
                            variant={retryTargets.length ? 'secondary' : 'primary'}
                          >
                            关闭
                          </Button>
                        </DialogClose>
                        {retryTargets.length > 0 && (
                          <Button
                            variant="danger"
                            onClick={() => {
                              dismiss('batch-delete-nodes-failed');
                              dismiss('batch-delete-nodes-partial');
                              setRetirement({ nodes: retryTargets, confirmed: false });
                            }}
                          >
                            处理离线节点
                          </Button>
                        )}
                      </>
                    ) : (
                      <>
                        <DialogClose asChild>
                          <Button ref={cancelDeleteRef} variant="secondary" disabled={busy}>
                            取消
                          </Button>
                        </DialogClose>
                        <Button
                          variant="danger"
                          loading={busy}
                          disabled={deletionBlocked}
                          onClick={handleBatchDelete}
                        >
                          <Trash2 size={16} strokeWidth={1.75} aria-hidden="true" />
                          <span className="tabular-nums">
                            {retirement ? '移除节点及服务' : `确认移除 ${targets.length} 台节点`}
                          </span>
                        </Button>
                      </>
                    )
                  }
                >
                  {deleteResult ? (
                    <div className="pb-4">
                      <ul className="max-h-60 divide-y-[1px] divide-border-subtle overflow-y-auto rounded-(--radius-control) border-[1px] border-border-subtle bg-surface-muted/40">
                        {deleteResult.failed.map((item) => (
                          <li key={item.id} className="space-y-0.5 px-3 py-2.5">
                            <div className="wrap-anywhere text-(length:--text-sm) font-medium text-foreground">
                              {item.name}
                            </div>
                            <div className="wrap-anywhere text-(length:--text-xs) text-(--status-negative-text)">
                              {item.message}
                            </div>
                          </li>
                        ))}
                      </ul>
                    </div>
                  ) : (
                    <div className="space-y-3 pb-4">
                      <ul
                        aria-label="待移除节点列表"
                        className="max-h-48 divide-y-[1px] divide-border-subtle overflow-y-auto rounded-(--radius-control) border-[1px] border-border-subtle bg-surface-muted/40"
                      >
                        {targets.map((node) => (
                          <li
                            key={node.id}
                            className="flex items-center justify-between gap-3 px-3 py-2"
                          >
                            <span className="min-w-0 wrap-anywhere text-(length:--text-sm) font-medium text-foreground">
                              {node.name || node.id}
                            </span>
                            <span className="inline-flex shrink-0 items-center gap-1.5 text-(length:--text-xs) text-text-secondary">
                              <span
                                aria-hidden="true"
                                className={`size-1.5 rounded-full ${
                                  node.state === 'online'
                                    ? 'bg-success'
                                    : node.state === 'offline'
                                      ? 'bg-danger'
                                      : node.state === 'pending'
                                        ? 'bg-warning'
                                        : 'bg-text-muted'
                                }`}
                              />
                              {nodeState(node.state)}
                            </span>
                          </li>
                        ))}
                      </ul>
                      {onlineSelectedCount > 0 && (
                        <p className="rounded-(--radius-control) border-[1px] border-danger/30 bg-(--danger-muted) px-3 py-2 text-(length:--text-xs) text-foreground tabular-nums">
                          所选节点包含 {onlineSelectedCount} 台在线节点，删除后将立即断开其 Agent
                          管理连接。
                        </p>
                      )}
                      <NodeRemovalNotice
                        allowOffline={
                          !!retirement || (!noneSelected && offlineIds.size === targets.length)
                        }
                        stale={staleSelection}
                        checked={retirement?.confirmed ?? false}
                        disabled={busy}
                        onChange={(confirmed) =>
                          setRetirement(
                            confirmed || reviewingRetry ? { nodes: targets, confirmed } : null,
                          )
                        }
                      />
                    </div>
                  )}
                </DialogContent>
              </Dialog>

              {onExitBatchMode && (
                <>
                  <span
                    aria-hidden="true"
                    className="hidden h-5 w-px shrink-0 bg-border sm:block"
                  />
                  <Tooltip content="退出批量选择 (Esc)">
                    <Button
                      variant="ghost"
                      size="sm"
                      disabled={busy}
                      aria-label="退出批量选择"
                      onClick={onExitBatchMode}
                      className="shrink-0 max-sm:hidden!"
                    >
                      <X size={15} strokeWidth={1.75} aria-hidden="true" />
                      退出
                    </Button>
                  </Tooltip>
                </>
              )}
            </div>
          </motion.div>
        </div>
      )}
    </AnimatePresence>
  );
}

function BatchTagsEditor({
  session,
  selectedNodes,
  tags,
  catalog,
  onCatalogChange,
  onChange,
  onClose,
}: {
  session: Session;
  selectedNodes: NodeRecord[];
  tags: Catalog['items'];
  catalog: Catalog | null;
  onCatalogChange: (catalog: Catalog) => void;
  onChange: () => void;
  onClose: () => void;
}) {
  const triStates = useMemo(() => computeTriStateTags(selectedNodes, tags), [selectedNodes, tags]);
  const [draft, setDraft] = useState<Record<string, TriStateValue>>(() =>
    Object.fromEntries(triStates.map((item) => [item.category.id, item.initial])),
  );
  const [search, setSearch] = useState('');
  const [busy, setBusy] = useState(false);
  const { toast } = useToastStack();
  const [, reportError] = useToastFeedback('error', 'batch-node-tags');
  const [, reportSuccess] = useToastFeedback('success');

  const initialMap = useMemo(
    () => Object.fromEntries(triStates.map((item) => [item.category.id, item.initial])),
    [triStates],
  );

  const visible = useMemo(() => {
    const q = search.trim().toLocaleLowerCase();
    return q ? triStates.filter((t) => t.category.name.toLocaleLowerCase().includes(q)) : triStates;
  }, [triStates, search]);

  const toAdd = useMemo(
    () =>
      triStates
        .filter((t) => initialMap[t.category.id] !== 'all' && draft[t.category.id] === 'all')
        .map((t) => t.category),
    [triStates, initialMap, draft],
  );
  const toRemove = useMemo(
    () =>
      triStates
        .filter((t) => initialMap[t.category.id] !== 'none' && draft[t.category.id] === 'none')
        .map((t) => t.category),
    [triStates, initialMap, draft],
  );

  async function apply() {
    if (busy || (!toAdd.length && !toRemove.length)) return;
    setBusy(true);
    reportError('');
    try {
      const activeCatalog = catalog ?? (await readCatalog());
      const steps = buildCategorySteps({
        addTagIds: toAdd.map((t) => t.id),
        removeTagIds: toRemove.map((t) => t.id),
      });
      const nextRev = await applyCategoryOperations({
        revision: activeCatalog.revision,
        nodeIds: selectedNodes.map((n) => n.id),
        steps,
        csrfToken: session.csrf_token,
      });
      onCatalogChange({ ...activeCatalog, revision: nextRev });
      onChange();
      reportSuccess(`已更新 ${selectedNodes.length} 台节点的标签。`);
      onClose();
    } catch (cause) {
      if (cause instanceof PartialCategoryApplyError) {
        onChange();
      }
      const conflict =
        (cause instanceof ApiError && cause.status === 409) ||
        (cause instanceof PartialCategoryApplyError &&
          cause.causeError instanceof ApiError &&
          cause.causeError.status === 409);
      if (conflict) {
        toast({
          id: 'batch-tags-conflict',
          type: 'error',
          title: '分类目录版本已变更',
          description: cause instanceof Error ? cause.message : '请重新读取最新目录后再试。',
          action: {
            label: '刷新目录',
            icon: RefreshCw,
            onClick: () => {
              void readCatalog()
                .then(onCatalogChange)
                .catch(() => {});
            },
          },
        });
      } else {
        reportError(cause instanceof Error ? cause.message : '批量更新标签失败。');
      }
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="divide-y-[1px] divide-border-subtle">
      <div className="px-4 py-3">
        <p className="text-(length:--text-sm) font-medium text-foreground">
          批量管理标签 ({selectedNodes.length} 台)
        </p>
        <p className="mt-0.5 text-(length:--text-xs) text-text-secondary">
          横线表示部分所选节点包含该标签
        </p>
      </div>
      <div className="space-y-3 p-4">
        {tags.length > 5 && (
          <SearchField
            hideLabel
            label="搜索标签"
            placeholder="筛选标签名称"
            value={search}
            onValueChange={setSearch}
          />
        )}
        <div className="max-h-56 space-y-2 overflow-y-auto rounded-(--radius-control) border-[1px] border-border-subtle bg-surface p-2">
          {visible.length === 0 ? (
            <p className="py-3 text-center text-(length:--text-xs) text-text-secondary">
              {tags.length ? '没有匹配的标签' : '暂无标签，请先在“分组与标签”中创建'}
            </p>
          ) : (
            visible.map(({ category, initial }) => {
              const current = draft[category.id] ?? initial;
              return (
                <div key={category.id} className="flex items-center justify-between gap-2">
                  <Checkbox
                    label={category.name}
                    disabled={busy}
                    checked={
                      current === 'all' ? true : current === 'mixed' ? 'indeterminate' : false
                    }
                    onCheckedChange={() => {
                      setDraft((prev) => {
                        const prevState = prev[category.id] ?? initial;
                        const nextState: TriStateValue =
                          prevState === 'mixed'
                            ? 'all'
                            : prevState === 'all'
                              ? 'none'
                              : initial === 'mixed'
                                ? 'mixed'
                                : 'all';
                        return { ...prev, [category.id]: nextState };
                      });
                    }}
                  />
                  {category.shared && (
                    <Badge tone="success" outline>
                      公开
                    </Badge>
                  )}
                </div>
              );
            })
          )}
        </div>
        {(toAdd.length > 0 || toRemove.length > 0) && (
          <div className="space-y-1 rounded-(--radius-control) border-[1px] border-border-subtle bg-surface-muted px-3 py-2 text-(length:--text-xs) text-text-secondary">
            {toAdd.length > 0 && (
              <p className="wrap-anywhere">添加：{toAdd.map((t) => t.name).join('、')}</p>
            )}
            {toRemove.length > 0 && (
              <p className="wrap-anywhere">移除：{toRemove.map((t) => t.name).join('、')}</p>
            )}
          </div>
        )}
      </div>
      <div className="flex items-center justify-end gap-2 px-4 py-3">
        <Button variant="secondary" size="sm" disabled={busy} onClick={onClose}>
          取消
        </Button>
        <Button
          variant="primary"
          size="sm"
          loading={busy}
          disabled={busy || (!toAdd.length && !toRemove.length)}
          onClick={() => void apply()}
        >
          应用变更
        </Button>
      </div>
    </div>
  );
}
