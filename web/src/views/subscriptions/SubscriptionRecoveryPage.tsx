import {
  AlertTriangle,
  ArrowRight,
  Check,
  ChevronRight,
  ExternalLink,
  ListFilter,
  Loader2,
  RefreshCw,
  ScanSearch,
  ShieldCheck,
  WifiOff,
} from 'lucide-react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Link, Navigate, useNavigate, useSearchParams } from 'react-router';
import { engineSyncError } from '@/api/engines';
import {
  adoptSubscriptionRecovery,
  checkSubscriptionRecovery,
  confirmSubscriptionEndpoint,
  getSubscriptionRecovery,
  listSubscriptionRecoveries,
  type RecoveryService,
  type RecoveryStatus,
} from '@/api/subscriptions';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { Drawer, DrawerContent, DrawerTrigger } from '@/components/arc/drawer/drawer';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { type LensItem, LensStrip } from '@/components/card-kit';
import EmptyStates from '@/components/empty-states';
import InitialSkeleton from '@/components/initial-skeleton';
import { useServerEvent } from '@/hooks/realtime';
import { useDebouncedSearchParam, useQueryChoice } from '@/hooks/use-query-choice';
import RecoveryChanges from './components/RecoveryChanges';
import RecoveryEndpoints from './components/RecoveryEndpoints';
import RecoveryEngineList from './components/RecoveryEngineList';
import RecoveryOrphans from './components/RecoveryOrphans';
import {
  buildRecoverySteps,
  filterRecoveries,
  findNextPendingEngine,
  isRecoveryTaskRunning,
  type RecoveryLens,
  recoveryStage,
  summarizeRecoveries,
} from './components/recovery-meta';
import { useDialogFocus } from './components/useDialogFocus';
import { isRecoveryPending, useSubscriptionsContext } from './context';

export default function SubscriptionRecoveryPage() {
  const { session, canManage, isAdmin, reloadRecoverySummary } = useSubscriptionsContext();
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  const { toast } = useToastStack();
  const confirmationFocus = useDialogFocus();

  const [pages, setPages] = useState<RecoveryStatus[][] | null>(null);
  const [page, setPage] = useState(1);
  const items = useMemo(() => pages?.flat() ?? null, [pages]);
  const pageItems = pages?.[page - 1];
  const [cursor, setCursor] = useState('');
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [lens, setLens] = useQueryChoice<RecoveryLens>('lens', 'all', [
    'all',
    'needs_check',
    'needs_confirm',
    'completed',
  ]);
  const [query, setQuery] = useDebouncedSearchParam('q', 200);
  const [switcherOpen, setSwitcherOpen] = useState(false);
  const [adopting, setAdopting] = useState(false);
  const [busyAction, setBusyAction] = useState<'check' | 'adopt' | null>(null);

  const selectedId = searchParams.get('engine') ?? '';

  const abort = useRef<AbortController | null>(null);
  const rowRead = useRef<{ id: string; controller: AbortController } | null>(null);
  const pageCount = useRef(1);
  const patches = useRef(new Map<string, RecoveryStatus>());
  const keys = useRef<Record<string, string>>({});

  const selectEngine = useCallback(
    (engineId: string) => {
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          if (engineId) next.set('engine', engineId);
          else next.delete('engine');
          return next;
        },
        { replace: true },
      );
    },
    [setSearchParams],
  );

  const load = useCallback(
    async (after = '') => {
      abort.current?.abort();
      const controller = new AbortController();
      abort.current = controller;
      if (after) setLoadingMore(true);
      else setLoading(true);
      patches.current.clear();
      try {
        let response = await listSubscriptionRecoveries(after, controller.signal);
        const batches = [response.items];
        let count = 1;
        while (
          !after &&
          count < pageCount.current &&
          response.next_cursor &&
          !controller.signal.aborted
        ) {
          response = await listSubscriptionRecoveries(response.next_cursor, controller.signal);
          batches.push(response.items);
          count++;
        }
        if (controller.signal.aborted) return;
        pageCount.current = after ? pageCount.current + 1 : count;
        const updated = batches.map((batch) =>
          batch.map((item) => patches.current.get(item.engine_id) ?? item),
        );
        setPages((old) => (after ? [...(old ?? []), ...updated] : updated));
        const lastPage = pageCount.current;
        setPage((current) => (after ? lastPage : Math.min(current, lastPage)));
        setCursor(response.next_cursor);
      } catch (error) {
        if (!controller.signal.aborted) {
          toast({
            id: 'subscription-recovery-load',
            type: 'error',
            title: '未能读取恢复核对状态',
            description: error instanceof Error ? error.message : '请刷新后重试。',
          });
        }
      } finally {
        if (abort.current === controller) {
          abort.current = null;
          patches.current.clear();
          if (!controller.signal.aborted) {
            setLoading(false);
            setLoadingMore(false);
          }
        }
      }
    },
    [toast],
  );

  useEffect(() => {
    if (!canManage) return;
    void load();
    return () => {
      abort.current?.abort();
      rowRead.current?.controller.abort();
    };
  }, [canManage, load]);

  useServerEvent(
    (event) => {
      if (!canManage) return;
      if (event.type === 'ready') {
        void load();
        return;
      }
      if (event.type !== 'change' || event.change.kind !== 'recovery') return;
      const row = event.change.recovery;
      if (!row) {
        void load();
        return;
      }
      if (rowRead.current?.id === row.engine_id) rowRead.current.controller.abort();
      if (abort.current) {
        if (patches.current.size >= 256) {
          void load();
          return;
        }
        patches.current.set(row.engine_id, row);
      }
      patchRow(row);
    },
    canManage ? [{ kind: 'recovery', all: true }] : [],
  );

  function patchRow(row: RecoveryStatus) {
    setPages(
      (old) =>
        old?.map((batch) => batch.map((item) => (item.engine_id === row.engine_id ? row : item))) ??
        old,
    );
  }

  const summary = useMemo(() => summarizeRecoveries(items ?? []), [items]);
  const filteredItems = useMemo(
    () => filterRecoveries(pageItems ?? [], lens, query),
    [pageItems, lens, query],
  );
  function changePage(value: number) {
    if (!pages || loading || loadingMore) return;
    if (value >= 1 && value <= pages.length) setPage(value);
    else if (value === pages.length + 1 && cursor) void load(cursor);
  }
  const hasFilter = lens !== 'all' || query.trim() !== '';

  const active = useMemo(() => {
    if (!filteredItems.length) return null;
    return filteredItems.find((item) => item.engine_id === selectedId) ?? filteredItems[0];
  }, [filteredItems, selectedId]);

  const activeIndex = useMemo(() => {
    if (!active) return -1;
    return filteredItems.findIndex((item) => item.engine_id === active.engine_id);
  }, [active, filteredItems]);

  const nextPendingEngine = useMemo(() => {
    if (!active || !items || isRecoveryPending(active)) return null;
    return findNextPendingEngine(items, active.engine_id);
  }, [active, items]);

  const lensItems = useMemo<LensItem<RecoveryLens>[]>(
    () => [
      { key: 'all', label: '全部受隔离引擎', count: summary.total },
      {
        key: 'needs_check',
        label: '待核对或有差异',
        count: summary.needsCheck,
        dotClass: summary.needsCheck > 0 ? 'bg-warning' : undefined,
      },
      {
        key: 'needs_confirm',
        label: '待清理或确认入口',
        count: summary.needsConfirm,
        dotClass: summary.needsConfirm > 0 ? 'bg-(--info)' : undefined,
      },
      {
        key: 'completed',
        label: '已完成核对',
        count: summary.completed,
        dotClass: summary.completed > 0 ? 'bg-success' : undefined,
      },
    ],
    [summary],
  );

  if (!canManage) return <Navigate to="/subscriptions" replace />;

  async function refreshRow(id: string) {
    rowRead.current?.controller.abort();
    const controller = new AbortController();
    rowRead.current = { id, controller };
    try {
      const row = await getSubscriptionRecovery(id, controller.signal);
      if (controller.signal.aborted) return;
      if (abort.current) patches.current.set(id, row);
      patchRow(row);
      void reloadRecoverySummary();
    } catch (error) {
      if (!controller.signal.aborted) {
        toast({
          type: 'error',
          id: 'subscription-recovery-load',
          title: '恢复核对状态读取失败',
          description: error instanceof Error ? error.message : '请刷新重试。',
        });
      }
    } finally {
      if (rowRead.current?.controller === controller) rowRead.current = null;
    }
  }

  async function checkEngine(item: RecoveryStatus) {
    if (busyAction) return;
    setBusyAction('check');
    keys.current[item.engine_id] ??= crypto.randomUUID();
    try {
      await checkSubscriptionRecovery(item, keys.current[item.engine_id], session);
      delete keys.current[item.engine_id];
      toast({ type: 'info', title: '已提交只读核对任务' });
      await refreshRow(item.engine_id);
    } catch (error) {
      toast({
        id: `subscription-recovery-check-${item.engine_id}`,
        type: 'error',
        title: '未能提交核对任务',
        description:
          error instanceof Error ? error.message : '请确认节点在线并支持当前 Agent 协议。',
      });
    } finally {
      setBusyAction(null);
    }
  }

  async function adoptEngine() {
    if (!active || busyAction) return;
    setBusyAction('adopt');
    try {
      await adoptSubscriptionRecovery(active, session);
      setAdopting(false);
      toast({ type: 'success', title: '已采用节点当前配置' });
      await refreshRow(active.engine_id);
    } catch (error) {
      toast({
        id: `subscription-recovery-adopt-${active.engine_id}`,
        type: 'error',
        title: '未能采用节点配置',
        description: error instanceof Error ? error.message : '请重新核对并检查节点权限。',
      });
    } finally {
      setBusyAction(null);
    }
  }

  async function handleConfirmEndpoint(
    engine: RecoveryStatus,
    service: RecoveryService,
    host: string,
    port: number,
  ): Promise<boolean> {
    try {
      await confirmSubscriptionEndpoint(engine, service, host, port, session);
      toast({ type: 'success', title: `已确认 ${service.name} 的公网入口` });
      await refreshRow(engine.engine_id);
      return true;
    } catch (error) {
      toast({
        id: `subscription-endpoint-${engine.engine_id}`,
        type: 'error',
        title: '未能确认公网入口',
        description: error instanceof Error ? error.message : '请刷新后重试。',
      });
      return false;
    }
  }

  function clearFilters() {
    setQuery('');
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        next.delete('lens');
        next.delete('q');
        return next;
      },
      { replace: true, preventScrollReset: true },
    );
  }

  const loaded = items !== null;
  const allLoadedCompleted =
    loaded && summary.total > 0 && summary.completed === summary.total && !cursor;
  const progressPct = summary.total > 0 ? Math.round((summary.completed / summary.total) * 100) : 0;

  const activeStage = active ? recoveryStage(active) : null;
  const activeTaskRunning = active ? isRecoveryTaskRunning(active) : false;
  const activeSteps = active ? buildRecoverySteps(active) : [];
  const configDone = active?.state === 'matched';
  const endpointStepNumber = active?.orphan_scan_state ? 3 : 2;
  const canCheckActive = Boolean(
    active && !busyAction && active.node_state === 'online' && !activeTaskRunning,
  );

  return (
    <div className="min-w-0 space-y-6">
      <LensStrip
        items={lensItems}
        activeKey={lens}
        onChange={setLens}
        label="按恢复核对阶段筛选引擎"
        loaded={loaded}
      />

      {/* Global Recovery Progress & Action Bar */}
      <section
        aria-label="恢复核对进度与操作"
        className="flex flex-wrap items-center justify-between gap-4 rounded-(--radius-surface) border border-border bg-surface px-4 py-3.5 sm:px-5"
      >
        <div className="flex min-w-0 flex-1 flex-col gap-2 sm:flex-row sm:items-center sm:gap-4">
          <div className="flex min-w-0 items-center gap-2.5">
            <ShieldCheck
              size={16}
              strokeWidth={1.75}
              className={allLoadedCompleted ? 'shrink-0 text-success' : 'shrink-0 text-accent'}
              aria-hidden="true"
            />
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-(length:--text-sm) font-medium text-foreground">
                  {allLoadedCompleted ? '全部受隔离引擎已完成核对' : '备份恢复隔离核对'}
                </span>
                {loaded && summary.total > 0 && (
                  <span className="text-(length:--text-xs) font-medium text-text-secondary tabular-nums">
                    已完成 {summary.completed} / {summary.total}
                    {cursor ? '+' : ''}
                  </span>
                )}
              </div>
              <p className="text-(length:--text-xs) text-text-secondary">
                {allLoadedCompleted
                  ? isAdmin
                    ? '现可前往订阅用户页为已吊销链接的成员重新签发订阅链接。'
                    : '所有隔离引擎已核对完成，请通知管理员重新签发个人订阅链接。'
                  : '只读核对与采用仅更新面板记录，不修改或重启节点进程。'}
              </p>
            </div>
          </div>

          {loaded && summary.total > 0 && (
            <div
              role="progressbar"
              aria-label="恢复核对进度"
              aria-valuenow={progressPct}
              aria-valuemin={0}
              aria-valuemax={100}
              className="w-full max-w-44 shrink-0 space-y-1 sm:ml-auto"
            >
              <div className="h-1.5 w-full overflow-hidden rounded-full bg-(--usage-track)">
                <div
                  className="h-full rounded-full motion-safe:transition-[width] motion-safe:duration-(--duration-standard)"
                  style={{
                    width: `${progressPct}%`,
                    backgroundColor: allLoadedCompleted ? 'var(--success)' : 'var(--accent)',
                  }}
                />
              </div>
            </div>
          )}
        </div>

        <div className="flex shrink-0 flex-wrap items-center gap-2">
          <Button
            type="button"
            size="sm"
            variant="secondary"
            loading={loading}
            disabled={loading}
            onClick={() => {
              void load();
              void reloadRecoverySummary();
            }}
          >
            <RefreshCw size={14} strokeWidth={1.75} aria-hidden="true" />
            刷新状态
          </Button>
          {isAdmin && (
            <Button
              type="button"
              size="sm"
              variant={allLoadedCompleted ? 'primary' : 'secondary'}
              onClick={() => void navigate('/subscriptions?status=inactive')}
            >
              前往签发新链接
              <ArrowRight size={14} strokeWidth={1.75} aria-hidden="true" />
            </Button>
          )}
        </div>
      </section>

      {items === null && loading && (
        <div className="v-card">
          <InitialSkeleton label="正在读取恢复核对状态" lines={6} />
        </div>
      )}

      {items === null && !loading && (
        <div className="v-card">
          <EmptyStates
            variant="unknown"
            title="恢复核对状态尚未读取"
            description="请重新读取受隔离引擎列表后再继续核对。"
            action={
              <Button
                type="button"
                variant="secondary"
                onClick={() => {
                  void load();
                  void reloadRecoverySummary();
                }}
              >
                <RefreshCw size={15} strokeWidth={1.75} aria-hidden="true" />
                重新加载
              </Button>
            }
          />
        </div>
      )}

      {items && items.length === 0 && (
        <div className="v-card">
          <EmptyStates
            variant="empty"
            title="没有需要核对的引擎"
            description="从备份恢复数据库后，受隔离的托管引擎会在此列出等待只读核对。"
          />
        </div>
      )}

      {items && items.length > 0 && (
        <div className="space-y-4">
          {/* Mobile / Tablet Compact Engine Switcher */}
          <div className="flex items-center justify-between gap-3 rounded-(--radius-surface) border border-border bg-surface p-4 lg:hidden">
            <div className="min-w-0 flex-1">
              <p className="text-(length:--text-xs) text-text-secondary tabular-nums">
                {active
                  ? `本页引擎（${activeIndex + 1} / ${filteredItems.length}）`
                  : '当前筛选下无匹配引擎'}
              </p>
              {active && activeStage ? (
                <div className="mt-1 flex flex-wrap items-center gap-2">
                  <span
                    className={`size-2 shrink-0 rounded-full ${
                      active.node_state === 'online' ? 'bg-success' : 'bg-(--border-strong)'
                    }`}
                    aria-hidden="true"
                  />
                  <span className="truncate text-(length:--text-sm) font-medium text-foreground">
                    {active.node_name} / {active.engine_name}
                  </span>
                  <Badge tone={activeStage.tone} size="sm" className="shrink-0">
                    {activeStage.label}
                  </Badge>
                </div>
              ) : (
                <p className="mt-1 text-(length:--text-sm) text-text-secondary">
                  清除筛选或切换至其他状态查看引擎
                </p>
              )}
            </div>
            <Drawer open={switcherOpen} onOpenChange={setSwitcherOpen}>
              <DrawerTrigger asChild>
                <Button type="button" size="sm" variant="secondary" className="min-h-11 shrink-0">
                  切换引擎
                </Button>
              </DrawerTrigger>
              <DrawerContent
                side="bottom"
                title="切换受隔离引擎"
                description={`已加载 ${items.length}${cursor ? '+' : ''} 个引擎，已完成 ${summary.completed} 个`}
              >
                <RecoveryEngineList
                  inDrawer
                  items={filteredItems}
                  pageLength={pageItems?.length ?? 0}
                  selectedId={active?.engine_id ?? ''}
                  query={query}
                  onQueryChange={setQuery}
                  hasFilter={hasFilter}
                  onClearFilters={clearFilters}
                  onSelect={(engineId) => {
                    selectEngine(engineId);
                    setSwitcherOpen(false);
                  }}
                  page={page}
                  hasNext={page < (pages?.length ?? 0) || Boolean(cursor)}
                  loading={loading || loadingMore}
                  onPageChange={changePage}
                />
              </DrawerContent>
            </Drawer>
          </div>

          <div className="grid min-w-0 items-start gap-6 lg:grid-cols-12">
            {/* Desktop Left Engine Queue */}
            <aside
              aria-label="隔离引擎队列"
              className="hidden min-w-0 overflow-hidden rounded-(--radius-surface) border border-border bg-surface lg:sticky lg:top-16 lg:col-span-4 lg:block"
            >
              <RecoveryEngineList
                items={filteredItems}
                pageLength={pageItems?.length ?? 0}
                selectedId={active?.engine_id ?? ''}
                query={query}
                onQueryChange={setQuery}
                hasFilter={hasFilter}
                onClearFilters={clearFilters}
                onSelect={selectEngine}
                page={page}
                hasNext={page < (pages?.length ?? 0) || Boolean(cursor)}
                loading={loading || loadingMore}
                onPageChange={changePage}
              />
            </aside>

            {/* Right Verification Workspace */}
            <section
              aria-label="引擎核对详情"
              className="min-w-0 rounded-(--radius-surface) border border-border bg-surface p-4 sm:p-6 lg:col-span-8"
            >
              {!active || !activeStage ? (
                <EmptyStates
                  headingLevel={2}
                  variant="no-results"
                  title="当前筛选下没有受隔离引擎"
                  description="可清除筛选条件，或在引擎列表中翻页。"
                  action={
                    <div className="flex flex-wrap items-center justify-center gap-2">
                      <Button type="button" variant="secondary" onClick={clearFilters}>
                        <ListFilter size={15} strokeWidth={1.75} aria-hidden="true" />
                        清除筛选
                      </Button>
                    </div>
                  }
                />
              ) : (
                <div className="min-w-0 space-y-5">
                  {/* Workspace Header */}
                  <header className="flex flex-wrap items-start justify-between gap-4 border-b border-border-subtle pb-4">
                    <div className="min-w-0 flex-1 space-y-2">
                      <div className="flex flex-wrap items-center gap-2.5">
                        <span
                          className={`size-2.5 shrink-0 rounded-full ${
                            active.node_state === 'online' ? 'bg-success' : 'bg-(--border-strong)'
                          }`}
                          aria-hidden="true"
                        />
                        <h2 className="font-title text-(length:--text-lg) font-medium text-foreground wrap-anywhere">
                          {active.node_name} / {active.engine_name}
                        </h2>
                        <Badge tone={activeStage.tone} size="sm" className="tabular-nums">
                          {activeStage.label}
                        </Badge>
                      </div>

                      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-(length:--text-xs) text-text-secondary tabular-nums">
                        <span>{active.node_state === 'online' ? '节点在线' : '节点离线'}</span>
                        {active.observed_revision > 0 && (
                          <span className="font-mono">修订 #{active.observed_revision}</span>
                        )}
                        <Link
                          to={`/nodes/${encodeURIComponent(active.node_id)}`}
                          className="inline-flex items-center gap-1 font-medium text-accent hover:underline"
                        >
                          查看节点详情
                          <ExternalLink size={12} strokeWidth={1.75} aria-hidden="true" />
                        </Link>
                      </div>
                    </div>

                    <div className="flex shrink-0 flex-wrap items-center gap-2">
                      {nextPendingEngine && (
                        <Button
                          type="button"
                          variant="primary"
                          onClick={() => {
                            if (!filterRecoveries([nextPendingEngine], lens, query).length) {
                              setLens('all');
                              setQuery('');
                            }
                            const index =
                              pages?.findIndex((batch) =>
                                batch.some(
                                  (item) => item.engine_id === nextPendingEngine.engine_id,
                                ),
                              ) ?? -1;
                            if (index >= 0) setPage(index + 1);
                            selectEngine(nextPendingEngine.engine_id);
                          }}
                        >
                          下一个待处理
                          <ChevronRight size={15} strokeWidth={1.75} aria-hidden="true" />
                        </Button>
                      )}
                      <Button
                        type="button"
                        variant={
                          !nextPendingEngine && active.state === 'pending' ? 'primary' : 'secondary'
                        }
                        disabled={!canCheckActive}
                        loading={activeTaskRunning || busyAction === 'check'}
                        onClick={() => void checkEngine(active)}
                      >
                        <ScanSearch size={15} strokeWidth={1.75} aria-hidden="true" />
                        {activeTaskRunning
                          ? '核对任务执行中'
                          : active.state === 'pending'
                            ? '发起只读核对'
                            : '重新核对'}
                      </Button>
                    </div>
                  </header>

                  {/* Contextual Notices */}
                  {active.task_state === 'failed' && active.error_code && (
                    <div
                      role="status"
                      className="flex items-start gap-2.5 rounded-(--radius-control) border border-danger/35 bg-(--danger-muted) px-3.5 py-3 text-(length:--text-xs) text-(--status-negative-text)"
                    >
                      <AlertTriangle
                        size={15}
                        strokeWidth={1.75}
                        className="mt-0.5 shrink-0"
                        aria-hidden="true"
                      />
                      <div className="min-w-0 space-y-0.5">
                        <p className="font-medium">最近只读核对失败</p>
                        <p>{engineSyncError(active.error_code)}</p>
                      </div>
                    </div>
                  )}

                  {active.node_state !== 'online' && (
                    <div
                      role="status"
                      className="flex items-start gap-2.5 rounded-(--radius-control) border border-warning/35 bg-(--warning-muted) px-3.5 py-3 text-(length:--text-xs) text-(--status-warning-text)"
                    >
                      <WifiOff
                        size={15}
                        strokeWidth={1.75}
                        className="mt-0.5 shrink-0"
                        aria-hidden="true"
                      />
                      <span>节点当前离线，请待节点恢复在线后再发起只读核对。</span>
                    </div>
                  )}

                  {active.draft_needs_review && (
                    <div className="flex flex-wrap items-center justify-between gap-2 rounded-(--radius-control) border border-border bg-surface-muted/45 px-3.5 py-2.5 text-(length:--text-xs) text-text-secondary">
                      <span>
                        该引擎保留了恢复前的备份草稿，后续修改配置前请在节点详情重新核对后发布。
                      </span>
                      <Link
                        to={`/nodes/${encodeURIComponent(active.node_id)}`}
                        className="inline-flex shrink-0 items-center gap-1 font-medium text-accent hover:underline"
                      >
                        前往节点详情
                        <ExternalLink size={12} strokeWidth={1.75} aria-hidden="true" />
                      </Link>
                    </div>
                  )}

                  {/* Horizontal Step Progress Overview */}
                  <ol
                    aria-label="当前引擎核对步骤"
                    className={`grid gap-2 ${
                      activeSteps.length === 3 ? 'sm:grid-cols-3' : 'sm:grid-cols-2'
                    }`}
                  >
                    {activeSteps.map((step) => (
                      <li
                        key={step.key}
                        className={`flex items-center justify-between gap-2 rounded-(--radius-control) border px-3 py-2.5 ${
                          step.active
                            ? 'border-(--table-row-selected-border) bg-(--table-row-selected)'
                            : 'border-border-subtle bg-surface-muted/35'
                        }`}
                      >
                        <div className="flex min-w-0 items-center gap-2">
                          <span
                            aria-hidden="true"
                            className={`flex size-5 shrink-0 items-center justify-center rounded-full border text-(length:--text-xs) font-medium tabular-nums ${
                              step.done
                                ? 'border-success/35 bg-(--success-muted) text-(--status-positive-text)'
                                : step.active
                                  ? 'border-accent/40 bg-(--accent-subtle) text-accent'
                                  : 'border-border bg-surface text-text-muted'
                            }`}
                          >
                            {step.done ? <Check size={11} strokeWidth={2.2} /> : step.index}
                          </span>
                          <span className="truncate text-(length:--text-xs) font-medium text-foreground">
                            {step.title}
                          </span>
                        </div>
                        <span
                          className={`shrink-0 text-(length:--text-xs) tabular-nums ${
                            step.tone === 'success'
                              ? 'text-(--status-positive-text)'
                              : step.tone === 'warning'
                                ? 'text-(--status-warning-text)'
                                : step.tone === 'danger'
                                  ? 'text-(--status-negative-text)'
                                  : step.tone === 'info'
                                    ? 'text-(--status-information-text)'
                                    : 'text-text-muted'
                          }`}
                        >
                          {step.statusLabel}
                        </span>
                      </li>
                    ))}
                  </ol>

                  {/* Step 1: Config Check & Adopt */}
                  <section
                    aria-label="步骤 1：核对节点当前配置"
                    className="rounded-(--radius-control) border border-border bg-surface p-4 sm:p-5"
                  >
                    <div className="flex flex-wrap items-start justify-between gap-3">
                      <div className="flex min-w-0 items-start gap-3">
                        <span
                          aria-hidden="true"
                          className={`mt-0.5 flex size-6 shrink-0 items-center justify-center rounded-full border text-(length:--text-xs) font-medium tabular-nums ${
                            configDone
                              ? 'border-success/35 bg-(--success-muted) text-(--status-positive-text)'
                              : activeTaskRunning
                                ? 'border-(--info)/35 bg-(--info-muted) text-(--status-information-text)'
                                : active.state === 'mismatch'
                                  ? 'border-warning/35 bg-(--warning-muted) text-(--status-warning-text)'
                                  : 'border-border bg-surface-muted text-text-secondary'
                          }`}
                        >
                          {configDone ? <Check size={13} strokeWidth={2} /> : 1}
                        </span>
                        <div className="min-w-0 space-y-1">
                          <div className="flex flex-wrap items-center gap-2">
                            <h3 className="text-(length:--text-sm) font-medium text-foreground">
                              核对节点当前配置
                            </h3>
                            <Badge
                              tone={
                                activeTaskRunning
                                  ? 'info'
                                  : configDone
                                    ? 'success'
                                    : active.state === 'mismatch'
                                      ? 'warning'
                                      : 'neutral'
                              }
                              size="sm"
                              className="tabular-nums"
                            >
                              {activeTaskRunning
                                ? '核对中'
                                : configDone
                                  ? active.runtime_status === 'not_installed'
                                    ? '节点未安装'
                                    : '已一致'
                                  : active.state === 'mismatch'
                                    ? `${active.changes.length || 1} 项配置差异`
                                    : '待核对'}
                            </Badge>
                          </div>
                          <p className="text-(length:--text-xs) text-text-secondary">
                            向节点派发只读检查任务，比对托管配置与恢复快照中的最后发布记录。
                          </p>
                        </div>
                      </div>
                    </div>

                    <div className="mt-4">
                      {active.state === 'pending' && (
                        <div className="flex flex-wrap items-center justify-between gap-3 rounded-(--radius-control) border border-border-subtle bg-surface-muted/45 px-3.5 py-3 text-(length:--text-xs) text-text-secondary">
                          <div className="flex min-w-0 items-center gap-2">
                            {activeTaskRunning && (
                              <Loader2
                                size={14}
                                strokeWidth={1.75}
                                className="shrink-0 animate-spin text-(--info) motion-reduce:animate-none"
                                aria-hidden="true"
                              />
                            )}
                            <span>
                              {activeTaskRunning
                                ? '已派发只读核对任务，节点回报后将自动更新当前状态。'
                                : active.node_state === 'online'
                                  ? '尚未比对节点现状，发起只读核对以确认配置是否一致。'
                                  : '节点上线后可发起只读核对。'}
                            </span>
                          </div>
                          {!activeTaskRunning && active.node_state === 'online' && (
                            <Button
                              type="button"
                              size="sm"
                              variant="secondary"
                              disabled={!canCheckActive}
                              loading={busyAction === 'check'}
                              onClick={() => void checkEngine(active)}
                            >
                              <ScanSearch size={14} strokeWidth={1.75} aria-hidden="true" />
                              立即核对
                            </Button>
                          )}
                        </div>
                      )}

                      {active.state === 'mismatch' && (
                        <div className="space-y-4">
                          <RecoveryChanges changes={active.changes} />
                          <div className="flex flex-wrap items-center justify-between gap-3 rounded-(--radius-control) border border-warning/35 bg-(--warning-muted) px-3.5 py-3">
                            <p className="text-(length:--text-xs) text-(--status-warning-text)">
                              确认以上脱敏差异符合预期后，可采用节点现状以继续确认公网入口。
                            </p>
                            <Button
                              type="button"
                              size="sm"
                              variant="primary"
                              disabled={Boolean(busyAction)}
                              onClick={() => setAdopting(true)}
                            >
                              <Check size={14} strokeWidth={1.75} aria-hidden="true" />
                              采用节点当前配置
                            </Button>
                          </div>
                        </div>
                      )}

                      {active.state === 'matched' && (
                        <div className="flex items-center gap-2 rounded-(--radius-control) border border-border-subtle bg-surface-muted/45 px-3.5 py-3 text-(length:--text-xs) text-(--status-positive-text)">
                          <Check
                            size={14}
                            strokeWidth={1.75}
                            className="shrink-0"
                            aria-hidden="true"
                          />
                          <span>
                            {active.runtime_status === 'not_installed'
                              ? 'Agent 确认该引擎当前未安装，原有旧服务选择已失效。'
                              : '节点当前托管配置已与面板记录核对一致。'}
                          </span>
                        </div>
                      )}
                    </div>
                  </section>

                  {/* Conditional Step 2: Orphan Shared Grants */}
                  {active.orphan_scan_state && (
                    <RecoveryOrphans
                      key={active.engine_id}
                      stepNumber={2}
                      engine={active}
                      session={session}
                      onRefresh={() => refreshRow(active.engine_id)}
                    />
                  )}

                  {/* Step 2 / 3: Public Endpoints Confirmation */}
                  <RecoveryEndpoints
                    key={`endpoints-${active.engine_id}`}
                    stepNumber={endpointStepNumber}
                    engine={active}
                    onConfirmEndpoint={(service, host, port) =>
                      handleConfirmEndpoint(active, service, host, port)
                    }
                  />
                </div>
              )}
            </section>
          </div>
        </div>
      )}

      <Dialog
        open={adopting}
        onOpenChange={(open) => {
          if (!busyAction) setAdopting(open);
        }}
      >
        <DialogContent
          data-subscription-management
          {...confirmationFocus}
          title="采用节点当前配置？"
          description={`将采用 ${active?.node_name ?? ''} / ${active?.engine_name ?? ''} 当前回报的托管配置以更新面板记录，并保留备份草稿供后续复核。此操作不会修改或重启节点进程。`}
          footer={
            <>
              <Button
                type="button"
                variant="secondary"
                disabled={Boolean(busyAction)}
                onClick={() => setAdopting(false)}
              >
                取消
              </Button>
              <Button
                type="button"
                loading={busyAction === 'adopt'}
                onClick={() => void adoptEngine()}
              >
                <Check size={16} strokeWidth={1.75} aria-hidden="true" />
                确认采用配置
              </Button>
            </>
          }
        />
      </Dialog>
    </div>
  );
}
