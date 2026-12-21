import { AlertCircle, RefreshCw, Undo2 } from 'lucide-react';
import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import { useBeforeUnload, useBlocker, useOutletContext } from 'react-router';
import type { Session } from '@/api/auth';
import { ApiError } from '@/api/client';
import { listAllNodes, type NodeRecord } from '@/api/nodes';
import {
  type Publication,
  previewStatus,
  publishStatus,
  readPublication,
  type StatusPage,
  type StatusVisibility,
} from '@/api/public-status';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogClose, DialogContent } from '@/components/arc/dialog/dialog';
import { Drawer, DrawerContent } from '@/components/arc/drawer/drawer';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import EmptyStates from '@/components/empty-states';
import InitialSkeleton from '@/components/initial-skeleton';
import { RefreshButton } from '@/components/refresh-button';
import { Teleport } from '@/components/teleport';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import StatusOverview from '@/views/public-status/components/StatusOverview';
import { stamp } from '@/views/public-status/format';
import StatusNodePool from './components/StatusNodePool';
import StatusPublicationHeader, { type StatusViewMode } from './components/StatusPublicationHeader';
import StatusPublishedEditor from './components/StatusPublishedEditor';
import {
  countInvalidDraftNodes,
  type DraftNode,
  formatChangeSummary,
  fromPublicationNodes,
  isDraftNodeValid,
  MAX_PUBLISHED_NODES,
  sortDraftNodesByAlias,
  sortDraftNodesByGroup,
  sortDraftNodesOnlineFirst,
  summarizeDraftChanges,
  toPublicationNodes,
} from './status-publication';

type ViewMode = StatusViewMode;
type PendingAction = 'publish' | 'save-draft' | 'disable' | null;

const subscribeNoop = () => () => {};

function visibilityOf(publication?: Publication): StatusVisibility {
  return {
    show_billing: Boolean(publication?.show_billing),
    daily_traffic_days: publication?.daily_traffic_days ?? 0,
  };
}

export default function StatusPageSettings() {
  const session = useOutletContext<Session>();
  const admin = session.user.role === 'admin';
  const [nodes, setNodes] = useState<NodeRecord[]>([]);
  const [saved, setSaved] = useState<Publication | null>(null);
  const [visibility, setVisibility] = useState(() => visibilityOf());
  const [draftNodes, setDraftNodes] = useState<DraftNode[]>([]);
  const [loading, setLoading] = useState(admin);
  const [loadError, setLoadError] = useState('');
  const [viewMode, setViewMode] = useState<ViewMode>('edit');
  const [mobilePickerOpen, setMobilePickerOpen] = useState(false);
  const [previewState, setPreviewState] = useState<{
    signature: string;
    page: StatusPage;
  } | null>(null);
  const [previewLoading, setPreviewLoading] = useState(false);
  const [previewError, setPreviewError] = useState('');
  const [pendingAction, setPendingAction] = useState<PendingAction>(null);
  const [confirmDisableOpen, setConfirmDisableOpen] = useState(false);
  const [confirmReloadOpen, setConfirmReloadOpen] = useState(false);
  const [reloadTick, setReloadTick] = useState(0);
  const busyRef = useRef(false);
  const previewSeqRef = useRef(0);
  const aliasInputRefs = useRef<Map<string, HTMLInputElement>>(new Map());

  const { toast } = useToastStack();
  const [, error] = useToastFeedback('error', 'status-publication');
  const [, success] = useToastFeedback('success');

  const publicUrl = useSyncExternalStore(
    subscribeNoop,
    () => new URL('/', window.location.origin).href,
    () => '/',
  );

  // biome-ignore lint/correctness/useExhaustiveDependencies: reloadTick triggers a fresh load and cancels any prior request.
  useEffect(() => {
    if (!admin) {
      setLoading(false);
      return;
    }
    const controller = new AbortController();
    setLoading(true);
    setLoadError('');
    Promise.all([readPublication(controller.signal), listAllNodes(controller.signal, false)])
      .then(([publication, nodeList]) => {
        if (controller.signal.aborted) return;
        setSaved(publication);
        setVisibility(visibilityOf(publication));
        setDraftNodes(fromPublicationNodes(publication.nodes));
        setNodes(nodeList);
        previewSeqRef.current += 1;
        setPreviewState(null);
        setPreviewLoading(false);
        setPreviewError('');
        setLoadError('');
        error('');
      })
      .catch((cause) => {
        if (controller.signal.aborted) return;
        const message = cause instanceof Error ? cause.message : '无法读取公开状态页配置，请重试。';
        setLoadError(message);
        error(message);
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [admin, reloadTick, error]);

  const nodeMap = useMemo(() => new Map(nodes.map((node) => [node.id, node])), [nodes]);
  const selectedIds = useMemo(() => new Set(draftNodes.map((node) => node.id)), [draftNodes]);
  const savedAliasMap = useMemo(
    () => new Map((saved?.nodes ?? []).map((node) => [node.id, node.alias])),
    [saved],
  );
  const onlineNodes = useMemo(() => nodes.filter((node) => node.state === 'online'), [nodes]);

  const changeSummary = useMemo(
    () =>
      saved
        ? summarizeDraftChanges(saved, draftNodes)
        : { dirty: false, added: 0, removed: 0, renamed: 0, reordered: false },
    [saved, draftNodes],
  );
  const billingChanged = saved !== null && Boolean(saved.show_billing) !== visibility.show_billing;
  const dailyChanged =
    saved !== null && (saved.daily_traffic_days ?? 0) !== visibility.daily_traffic_days;
  const dirty = changeSummary.dirty || billingChanged || dailyChanged;
  const invalidCount = useMemo(() => countInvalidDraftNodes(draftNodes), [draftNodes]);
  const hasErrors = invalidCount > 0;
  const draftSignature = useMemo(
    () => JSON.stringify([draftNodes, visibility]),
    [draftNodes, visibility],
  );
  const busy = pendingAction !== null || loading;

  const blocker = useBlocker(dirty && pendingAction === null);

  useBeforeUnload((event) => {
    if (dirty) {
      event.preventDefault();
      event.returnValue = '';
    }
  });

  const triggerReload = useCallback(() => {
    setConfirmReloadOpen(false);
    setReloadTick((tick) => tick + 1);
  }, []);

  const focusFirstInvalid = useCallback(() => {
    const first = draftNodes.find((entry) => !isDraftNodeValid(entry));
    if (!first) return;
    setViewMode('edit');
    window.requestAnimationFrame(() => {
      const input = aliasInputRefs.current.get(first.id);
      if (input) {
        input.scrollIntoView({ behavior: 'smooth', block: 'center' });
        input.focus();
      }
    });
  }, [draftNodes]);

  const loadPreview = useCallback(
    async (targetNodes: DraftNode[], options: StatusVisibility) => {
      if (!saved || targetNodes.length === 0 || countInvalidDraftNodes(targetNodes) > 0) return;
      const seq = ++previewSeqRef.current;
      setPreviewLoading(true);
      setPreviewError('');
      try {
        const page = await previewStatus(
          {
            revision: saved.revision,
            ...options,
            enabled: true,
            nodes: toPublicationNodes(targetNodes),
          },
          session.csrf_token,
        );
        if (previewSeqRef.current !== seq) return;
        setPreviewState({ signature: JSON.stringify([targetNodes, options]), page });
        error('');
      } catch (cause) {
        if (previewSeqRef.current !== seq) return;
        const message = cause instanceof Error ? cause.message : '无法生成访客预览，请重试。';
        setPreviewError(message);
        error(message);
      } finally {
        if (previewSeqRef.current === seq) setPreviewLoading(false);
      }
    },
    [saved, session.csrf_token, error],
  );

  async function handleModeChange(nextMode: ViewMode) {
    if (nextMode === 'preview' && draftNodes.length > 0 && hasErrors) {
      error('请先修正公开别名错误后再预览。');
      focusFirstInvalid();
      return;
    }
    setViewMode(nextMode);
    if (
      nextMode === 'preview' &&
      draftNodes.length > 0 &&
      (!previewState || previewState.signature !== draftSignature)
    ) {
      await loadPreview(draftNodes, visibility);
    }
  }

  function handleVisibilityChange(next: StatusVisibility) {
    setVisibility(next);
    if (viewMode === 'preview' && draftNodes.length > 0 && !hasErrors) {
      void loadPreview(draftNodes, next);
    }
  }

  async function persist(
    payload: Publication,
    nextDraftNodes: DraftNode[],
    action: Exclude<PendingAction, null>,
  ) {
    if (busyRef.current) return;
    busyRef.current = true;
    setPendingAction(action);
    error('');
    try {
      await publishStatus(payload, session.csrf_token);
      const nextSaved: Publication = {
        ...payload,
        revision: payload.revision + 1,
      };
      setSaved(nextSaved);
      setDraftNodes(nextDraftNodes);
      if (action === 'publish') {
        success(saved?.enabled ? '公开状态页更改已发布。' : '公开状态页已发布。');
      } else if (action === 'save-draft') {
        success('状态页草稿已保存。');
      } else {
        success('公开状态页已关闭。');
        setConfirmDisableOpen(false);
      }
    } catch (cause) {
      if (cause instanceof ApiError && cause.status === 409) {
        toast({
          id: 'status-publication',
          type: 'error',
          title: '发布配置已被其他会话修改',
          description: '本地编排已保留，请读取最新配置后重新保存。',
          action: {
            label: '读取最新配置',
            onClick: triggerReload,
          },
        });
      } else {
        error(cause instanceof Error ? cause.message : '操作失败，请重试。');
      }
    } finally {
      busyRef.current = false;
      setPendingAction(null);
    }
  }

  function addNodesToDraft(candidates: NodeRecord[]) {
    const remaining = MAX_PUBLISHED_NODES - draftNodes.length;
    if (remaining <= 0) {
      error(`公开状态页最多展示 ${MAX_PUBLISHED_NODES} 台节点。`);
      return;
    }
    const additions: DraftNode[] = [];
    for (const node of candidates) {
      if (selectedIds.has(node.id)) continue;
      if (additions.length >= remaining) break;
      additions.push({ id: node.id, alias: node.name });
    }
    if (additions.length === 0) return;
    const skipped =
      candidates.filter((node) => !selectedIds.has(node.id)).length - additions.length;
    setDraftNodes((current) => [...current, ...additions]);
    if (skipped > 0) {
      toast({
        id: 'status-node-limit',
        type: 'info',
        title: `已添加 ${additions.length} 台节点`,
        description: `受 ${MAX_PUBLISHED_NODES} 台数量上限限制，另有 ${skipped} 台节点未加入。`,
      });
    }
  }

  function removeNodesFromDraft(ids: string[]) {
    const target = new Set(ids);
    setDraftNodes((current) => current.filter((item) => !target.has(item.id)));
  }

  function toggleNodeInDraft(node: NodeRecord, checked: boolean) {
    if (checked) {
      addNodesToDraft([node]);
    } else {
      setDraftNodes((current) => current.filter((item) => item.id !== node.id));
    }
  }

  function updateDraftNode(id: string, patch: Partial<Pick<DraftNode, 'alias'>>) {
    setDraftNodes((current) =>
      current.map((item) => (item.id === id ? { ...item, ...patch } : item)),
    );
  }

  function resetAllAliases() {
    setDraftNodes((current) =>
      current.map((item) => {
        const original = nodeMap.get(item.id)?.name;
        return original ? { ...item, alias: original } : item;
      }),
    );
  }

  function handleClearAll() {
    if (draftNodes.length === 0) return;
    const previous = draftNodes;
    setDraftNodes([]);
    toast({
      id: 'status-clear-draft',
      type: 'info',
      title: `已清空 ${previous.length} 台已选节点`,
      description: '发布前仍可撤销或放弃更改。',
      action: {
        label: '撤销',
        onClick: () => setDraftNodes(previous),
      },
    });
  }

  const headerTeleport = (
    <Teleport to="#panel-header">
      <span className="block truncate text-(length:--text-lg) font-medium text-foreground">
        公开状态页
      </span>
    </Teleport>
  );

  if (!admin) {
    return (
      <>
        {headerTeleport}
        <section className="v-card" aria-label="公开状态页">
          <EmptyStates
            variant="forbidden"
            title="需要管理员权限"
            description={`当前账号 ${session.user.username} 无法管理公开状态页。`}
          />
        </section>
      </>
    );
  }

  if (!saved && loading) {
    return (
      <>
        {headerTeleport}
        <section className="v-card" aria-busy="true" aria-label="公开状态页">
          <InitialSkeleton label="正在读取公开状态页配置" lines={4} />
        </section>
      </>
    );
  }

  if (!saved) {
    return (
      <>
        {headerTeleport}
        <section className="v-card" aria-label="公开状态页">
          <EmptyStates
            variant="unknown"
            title="发布配置尚未读取"
            description={loadError || '无法读取公开状态页配置，请重试。'}
            action={
              <Button variant="secondary" onClick={triggerReload}>
                <RefreshCw size={16} strokeWidth={1.75} aria-hidden="true" />
                重新读取配置
              </Button>
            }
          />
        </section>
      </>
    );
  }

  const activePreview =
    previewState && (previewState.signature === draftSignature || previewLoading)
      ? previewState.page
      : null;
  const canPublish =
    !busy &&
    draftNodes.length > 0 &&
    draftNodes.length <= MAX_PUBLISHED_NODES &&
    !hasErrors &&
    (!saved.enabled || dirty);

  const diffDescription = [
    formatChangeSummary(changeSummary),
    billingChanged &&
      (visibility.show_billing ? '公开价格、租期与到期日' : '隐藏价格、租期与到期日'),
    dailyChanged &&
      (visibility.daily_traffic_days
        ? `公开近 ${visibility.daily_traffic_days} 天的每日流量`
        : '关闭每日流量查询'),
  ]
    .filter(Boolean)
    .join('，');
  const statusBarHint = hasErrors
    ? `存在 ${invalidCount} 项公开别名错误，请修正后发布`
    : draftNodes.length === 0 && !saved.enabled
      ? '至少选择 1 台节点后即可发布公开状态页'
      : draftNodes.length === 0 && saved.enabled
        ? '已选列表为空时无法发布；如需下线请点击上方「关闭公开页」'
        : dirty
          ? `待发布变更：${diffDescription}（共 ${draftNodes.length} 台）`
          : saved.enabled
            ? `线上运行中，对外展示 ${saved.nodes.length} 台节点`
            : `草稿已选 ${draftNodes.length} 台节点，尚未对外开放`;

  return (
    <div className="min-w-0 space-y-6">
      {headerTeleport}

      <StatusPublicationHeader
        enabled={saved.enabled}
        revision={saved.revision}
        dirty={dirty}
        publicUrl={publicUrl}
        viewMode={viewMode}
        visibility={visibility}
        loading={loading}
        busy={busy}
        onModeChange={(nextMode) => void handleModeChange(nextMode)}
        onVisibilityChange={handleVisibilityChange}
        onReload={() => {
          if (dirty) setConfirmReloadOpen(true);
          else triggerReload();
        }}
        onRequestDisable={() => setConfirmDisableOpen(true)}
      />

      {viewMode === 'edit' ? (
        <div className="grid min-w-0 items-start gap-6 lg:grid-cols-[21rem_minmax(0,1fr)] xl:grid-cols-[23.5rem_minmax(0,1fr)]">
          <aside
            aria-label="可选节点库"
            className="v-card hidden min-w-0 space-y-4 lg:sticky lg:top-4 lg:block"
          >
            <div className="flex items-baseline justify-between gap-2">
              <h3 className="text-(length:--text-base) font-medium text-foreground">节点库</h3>
              <span className="text-(length:--text-xs) text-text-secondary tabular-nums">
                已选 {selectedIds.size} / {nodes.length}
              </span>
            </div>
            <StatusNodePool
              nodes={nodes}
              selectedIds={selectedIds}
              disabled={busy}
              onToggleNode={toggleNodeInDraft}
              onAddNodes={addNodesToDraft}
              onRemoveNodes={removeNodesFromDraft}
            />
          </aside>

          <StatusPublishedEditor
            entries={draftNodes}
            nodeMap={nodeMap}
            savedAliasMap={savedAliasMap}
            onlineCount={onlineNodes.length}
            disabled={busy}
            aliasInputRefs={aliasInputRefs}
            onOpenMobilePicker={() => setMobilePickerOpen(true)}
            onFocusFirstInvalid={focusFirstInvalid}
            onUpdateNode={updateDraftNode}
            onReorderNodes={setDraftNodes}
            onRemoveNode={(id) =>
              setDraftNodes((current) => current.filter((item) => item.id !== id))
            }
            onAddAllOnline={() => addNodesToDraft(onlineNodes)}
            onSortByAlias={() => setDraftNodes((current) => sortDraftNodesByAlias(current))}
            onSortOnlineFirst={() =>
              setDraftNodes((current) => sortDraftNodesOnlineFirst(current, nodeMap))
            }
            onSortByGroup={() =>
              setDraftNodes((current) => sortDraftNodesByGroup(current, nodeMap))
            }
            onResetAliases={resetAllAliases}
            onClearAll={handleClearAll}
          />
        </div>
      ) : (
        <section className="space-y-4" aria-label="访客预览">
          <div className="v-card flex flex-wrap items-center justify-between gap-3">
            <div className="flex flex-wrap items-center gap-2.5">
              <h3 className="text-(length:--text-base) font-medium text-foreground">
                访客视角预览
              </h3>
              <Badge tone={dirty || !saved.enabled ? 'warning' : 'success'}>
                {dirty || !saved.enabled ? '当前草稿效果' : '与线上页面一致'}
              </Badge>
              {activePreview && (
                <span className="text-(length:--text-xs) text-text-secondary tabular-nums">
                  快照时间 {stamp(activePreview.at)}
                </span>
              )}
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <RefreshButton
                label="刷新预览"
                size="sm"
                loading={previewLoading}
                disabled={busy || previewLoading || draftNodes.length === 0 || hasErrors}
                onClick={() => void loadPreview(draftNodes, visibility)}
              />
              <Button
                type="button"
                variant="secondary"
                size="sm"
                onClick={() => setViewMode('edit')}
              >
                返回编排
              </Button>
            </div>
          </div>

          {draftNodes.length === 0 ? (
            <div className="v-card">
              <EmptyStates
                headingLevel={3}
                compact
                variant="empty"
                title="尚未选择公开节点"
                description="请先添加至少 1 台节点，再查看访客状态页效果。"
                action={
                  <Button type="button" variant="secondary" onClick={() => setViewMode('edit')}>
                    返回选择节点
                  </Button>
                }
              />
            </div>
          ) : previewLoading && !activePreview ? (
            <div className="v-card" aria-busy="true">
              <InitialSkeleton label="正在生成访客预览" lines={5} />
            </div>
          ) : !activePreview ? (
            <div className="v-card">
              <EmptyStates
                headingLevel={3}
                compact
                variant="unknown"
                title="预览尚未生成"
                description={previewError || '无法生成访客预览，请刷新重试。'}
                action={
                  <Button
                    type="button"
                    variant="secondary"
                    disabled={hasErrors}
                    onClick={() => void loadPreview(draftNodes, visibility)}
                  >
                    重试预览
                  </Button>
                }
              />
            </div>
          ) : (
            <div className="rounded-(--radius-surface) border-[1px] border-border bg-background p-4 sm:p-5">
              <StatusOverview preview page={activePreview} now={Date.parse(activePreview.at)} />
            </div>
          )}
        </section>
      )}

      <footer
        className={`sticky max-lg:[@media(height<30rem)]:static bottom-[max(0.75rem,env(safe-area-inset-bottom,0px))] z-20 flex flex-wrap items-center justify-between gap-3 rounded-(--radius-surface) border-[1px] bg-surface-raised px-4 py-3 shadow-(--shadow-raised) sm:px-5 ${
          dirty ? 'border-border-strong' : 'border-border'
        }`}
      >
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <p
            className={`text-(length:--text-xs) tabular-nums ${
              hasErrors ? 'font-medium text-danger' : 'text-text-secondary'
            }`}
            role="status"
            aria-live="polite"
          >
            {statusBarHint}
          </p>
          {hasErrors && (
            <Button type="button" variant="ghost" size="sm" onClick={focusFirstInvalid}>
              <AlertCircle size={14} strokeWidth={1.75} aria-hidden="true" />
              <span>定位错误</span>
            </Button>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {dirty && (
            <Button
              type="button"
              variant="ghost"
              disabled={busy}
              onClick={() => {
                const nextNodes = fromPublicationNodes(saved.nodes);
                const nextVisibility = visibilityOf(saved);
                previewSeqRef.current += 1;
                setDraftNodes(nextNodes);
                setVisibility(nextVisibility);
                setPreviewState(null);
                setPreviewLoading(false);
                if (viewMode === 'preview' && nextNodes.length > 0) {
                  void loadPreview(nextNodes, nextVisibility);
                }
              }}
            >
              放弃更改
            </Button>
          )}
          {!saved.enabled && dirty && (
            <Button
              type="button"
              variant="secondary"
              loading={pendingAction === 'save-draft'}
              disabled={busy || hasErrors}
              onClick={() =>
                void persist(
                  {
                    revision: saved.revision,
                    ...visibility,
                    enabled: false,
                    nodes: toPublicationNodes(draftNodes),
                  },
                  draftNodes,
                  'save-draft',
                )
              }
            >
              保存草稿
            </Button>
          )}
          <Button
            type="button"
            variant="primary"
            loading={pendingAction === 'publish'}
            disabled={!canPublish}
            onClick={() =>
              void persist(
                {
                  revision: saved.revision,
                  ...visibility,
                  enabled: true,
                  nodes: toPublicationNodes(draftNodes),
                },
                draftNodes,
                'publish',
              )
            }
          >
            {saved.enabled ? (dirty ? '发布更改' : '已同步') : '发布状态页'}
          </Button>
        </div>
      </footer>

      <Drawer open={mobilePickerOpen} onOpenChange={setMobilePickerOpen}>
        <DrawerContent
          side="bottom"
          title="选择公开节点"
          titleDetail={`已选 ${selectedIds.size} / ${MAX_PUBLISHED_NODES}`}
          aria-describedby={undefined}
          className="max-h-[min(86dvh,42rem)]! lg:hidden!"
          footer={
            <div className="flex items-center justify-between gap-3">
              <span className="text-(length:--text-xs) text-text-secondary tabular-nums">
                已选 {selectedIds.size} / {nodes.length} 台节点
              </span>
              <Button type="button" variant="primary" onClick={() => setMobilePickerOpen(false)}>
                完成选择
              </Button>
            </div>
          }
        >
          <StatusNodePool
            nodes={nodes}
            selectedIds={selectedIds}
            disabled={busy}
            listMaxHeightClass="max-h-[46dvh]"
            onToggleNode={toggleNodeInDraft}
            onAddNodes={addNodesToDraft}
            onRemoveNodes={removeNodesFromDraft}
          />
        </DrawerContent>
      </Drawer>

      <Dialog
        open={confirmDisableOpen}
        onOpenChange={(open) => {
          if (pendingAction !== 'disable') setConfirmDisableOpen(open);
        }}
      >
        <DialogContent
          title="关闭公开状态页？"
          description={`关闭后，/ 与公开节点历史接口将立即停止对外访问。当前已配置的 ${saved.nodes.length} 台节点与别名会保留，后续可直接重新发布。`}
          footer={
            <>
              <DialogClose asChild>
                <Button type="button" variant="secondary" disabled={pendingAction === 'disable'}>
                  取消
                </Button>
              </DialogClose>
              <Button
                type="button"
                variant="danger"
                loading={pendingAction === 'disable'}
                disabled={busy}
                onClick={() =>
                  void persist(
                    {
                      revision: saved.revision,
                      ...visibilityOf(saved),
                      enabled: false,
                      nodes: saved.nodes,
                    },
                    draftNodes,
                    'disable',
                  )
                }
              >
                关闭公开页
              </Button>
            </>
          }
        />
      </Dialog>

      <Dialog open={confirmReloadOpen} onOpenChange={setConfirmReloadOpen}>
        <DialogContent
          title="重新读取服务器配置？"
          description="当前存在尚未发布的本地修改，重新读取将放弃这些草稿更改并加载服务器最新配置。"
          footer={
            <>
              <DialogClose asChild>
                <Button type="button" variant="secondary">
                  保留草稿
                </Button>
              </DialogClose>
              <Button type="button" variant="danger" onClick={triggerReload}>
                重新读取
              </Button>
            </>
          }
        />
      </Dialog>

      <Dialog
        open={blocker.state === 'blocked'}
        onOpenChange={(open) => {
          if (!open && blocker.state === 'blocked') blocker.reset();
        }}
      >
        <DialogContent
          title="放弃未保存的编排修改？"
          description="离开后，对节点、顺序、别名和公开设置的修改不会保存。"
          footer={
            <>
              <Button
                type="button"
                variant="secondary"
                onClick={() => {
                  if (blocker.state === 'blocked') blocker.reset();
                }}
              >
                继续编辑
              </Button>
              <Button
                type="button"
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
    </div>
  );
}
