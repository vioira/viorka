import {
  AlertTriangle,
  ArrowUpRight,
  ChevronRight,
  Eye,
  Link2,
  ListFilter,
  Plus,
  RefreshCw,
  Waypoints,
} from 'lucide-react';
import { useCallback, useEffect, useEffectEvent, useMemo, useRef, useState } from 'react';
import { Link, useLocation, useNavigate, useOutletContext, useSearchParams } from 'react-router';
import type { Session } from '@/api/auth';
import {
  type Connection,
  engineConnections,
  engineNames,
  engineSyncError,
  retryEngineSync,
} from '@/api/engines';
import { listProxyServices } from '@/api/proxy-services';
import { landingLabels, listAllRelays, type RelaySummary } from '@/api/relays';
import { Badge, type BadgeTone } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Drawer, DrawerContent, DrawerTrigger } from '@/components/arc/drawer/drawer';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import { Select } from '@/components/arc/select/select';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import {
  CardGridSkeleton,
  EndpointCopyButton,
  type LensItem,
  LensStrip,
  shouldHandleCardClick,
} from '@/components/card-kit';
import EmptyStates from '@/components/empty-states';
import EngineConnectionsDialog from '@/components/engine-connections';
import { FilterSearch } from '@/components/mobile-filters';
import { NodeStatusLink } from '@/components/node-status';
import Pagination from '@/components/pagination';
import { nodeEnginePath } from '@/components/proxy/relay-meta';
import { RefreshButton } from '@/components/refresh-button';
import { useRealtimeConnection } from '@/hooks/realtime';
import { useSessionSnapshots } from '@/hooks/session-snapshots-context';
import { useListChanges } from '@/hooks/use-list-changes';
import { patchQuery, queryChoice, useDebouncedSearchParam } from '@/hooks/use-query-choice';
import { useSnapshotRead } from '@/hooks/use-snapshot';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import { useUrlPage } from '@/hooks/use-url-page';
import { formatSoftwareVersion } from '@/utils/software-version';
import RelayDraftDrawer from '@/views/relay-routes/components/RelayDraftDrawer';
import RelayPublishDialog from '@/views/relay-routes/components/RelayPublishDialog';
import AddServiceDialog from './components/AddServiceDialog';
import ServiceInspectorDrawer from './components/ServiceInspectorDrawer';
import { type ServiceRow, serviceRow } from './service-data';

type StatusLens = 'all' | 'running' | 'pending' | 'attention';
type RelayFilter = 'all' | 'relayed' | 'direct';

function runtimeBadgeTone(runtime: string): BadgeTone {
  if (runtime === '运行中') return 'success';
  if (runtime === '异常') return 'danger';
  if (runtime === '未发布') return 'warning';
  return 'neutral';
}

export default function ProxyServicesPage() {
  const { user } = useOutletContext<Session>();
  return <ServiceWorkspace key={`${user.id}/${user.role}`} />;
}
function ServiceWorkspace() {
  const navigate = useNavigate();
  const [params, setParams] = useSearchParams();
  const session = useOutletContext<Session>();
  const { toast } = useToastStack();
  const canManage = session.user.role !== 'viewer';

  const location = useLocation();
  const { pageIndex, pageSize, write } = useUrlPage(50, 50);
  const [, report] = useToastFeedback('error');

  const lens = queryChoice(params.get('status'), 'all', ['running', 'pending', 'attention']);
  const [queryInput, setQueryInput, query, discardSearch] = useDebouncedSearchParam('q', 200, [
    'pageIndex',
  ]);
  const rawNode = params.get('node') ?? '';
  const node = /^[A-Za-z0-9_-]{1,64}$/.test(rawNode) ? rawNode : 'all';
  const engine = queryChoice(params.get('engine'), 'all', engineNames);
  const relayFilter = queryChoice(params.get('access'), 'all', ['relayed', 'direct']);
  function updateFilter(key: string, value: string, defaultValue = 'all') {
    void setParams(
      patchQuery(params, { [key]: value === defaultValue ? null : value, pageIndex: null }),
      { replace: true, preventScrollReset: true },
    );
  }
  const setLens = (value: StatusLens) => updateFilter('status', value);
  const setNode = (value: string) => updateFilter('node', value);
  const setEngine = (value: string) => updateFilter('engine', value);
  const setRelayFilter = (value: RelayFilter) => updateFilter('access', value);
  const [mobileFilterOpen, setMobileFilterOpen] = useState(false);

  const selectedId = params.get('service');
  const requestedSelection = useEffectEvent(() =>
    selectedId && /^[A-Za-z0-9_-]{1,64}\/[A-Za-z0-9_-]{1,64}$/.test(selectedId)
      ? selectedId
      : undefined,
  );
  // The optional selected service is only used by the live inspector.
  const key = JSON.stringify({
    pageIndex,
    pageSize,
    q: query.trim() || undefined,
    status: lens === 'all' ? undefined : lens,
    node: node === 'all' ? undefined : node,
    engine: engine === 'all' ? undefined : engine,
    access: relayFilter === 'all' ? undefined : relayFilter,
  });
  const read = useCallback(
    (signal: AbortSignal) =>
      listProxyServices({ ...JSON.parse(key), selected: requestedSelection() }, signal),
    [key],
  );
  const list = useSnapshotRead(useSessionSnapshots().services, key, read);
  const { loading, refresh, error, access } = list;
  useListChanges(refresh, !list.revoked);
  const { connected } = useRealtimeConnection();
  const current = connected ? list.current : undefined;
  const data = list.data ?? null;
  const rows = useMemo(() => data?.items.map((item) => serviceRow(item)) ?? [], [data]);
  const selectedItem =
    current?.items.find((item) => item.id === selectedId) ??
    (current?.selected?.id === selectedId ? current.selected : undefined);
  const selected = selectedItem ? serviceRow(selectedItem) : null;
  const previousId = useRef(selectedId);
  useEffect(() => {
    if (previousId.current !== selectedId && selectedId && !selected) refresh();
    previousId.current = selectedId;
  }, [selectedId, selected, refresh]);
  useEffect(() => {
    report(error);
  }, [error, report]);
  const [adding, setAdding] = useState(false);
  const [relayDraftTarget, setRelayDraftTarget] = useState<ServiceRow | null>(null);
  const [relayReview, setRelayReview] = useState<RelaySummary | null>(null);
  const showServiceDetails = !relayDraftTarget && !relayReview;
  const [connections, setConnections] = useState<Connection[] | null>(null);
  const [connectionNode, setConnectionNode] = useState('');
  const [connectionEngine, setConnectionEngine] = useState('');
  const [connectionRelays, setConnectionRelays] = useState<RelaySummary[]>([]);
  const [revealing, setRevealing] = useState(false);
  const [retrying, setRetrying] = useState(false);

  const focusRef = useRef<HTMLElement | null>(null);
  const connectionFocus = useRef<HTMLElement | null>(null);
  const connectionRequest = useRef(0);
  const linkRequest = useRef<AbortController | null>(null);

  useEffect(
    () => () => {
      connectionRequest.current++;
      linkRequest.current?.abort();
    },
    [],
  );

  useEffect(() => {
    void access;
    void connected;
    linkRequest.current?.abort();
    connectionRequest.current++;
    setRevealing(false);
    setConnectionRelays([]);
    setConnections(null);
    setRelayReview(null);
    setRelayDraftTarget(null);
    setAdding(false);
  }, [access, connected]);

  const counts = data?.counts ?? { all: 0, running: 0, pending: 0, attention: 0 };

  async function reveal(row: ServiceRow) {
    const request = ++connectionRequest.current;
    linkRequest.current?.abort();
    const controller = new AbortController();
    linkRequest.current = controller;
    if (row.service.shared_users) {
      setRevealing(false);
      openInspector(row, 'grants');
      return;
    }
    connectionFocus.current =
      document.activeElement instanceof HTMLElement ? document.activeElement : null;
    setRevealing(true);
    report('');
    try {
      const [result, routes] = await Promise.all([
        engineConnections(row.engine.id, session),
        row.relay_summary.total
          ? listAllRelays(row.engine.id, row.service.id, controller.signal)
          : [],
      ]);
      if (request !== connectionRequest.current) return;
      setConnectionNode(row.node.id);
      setConnectionEngine(row.engine.id);
      setConnectionRelays(routes);
      setConnections(result.filter((item) => item.service_id === row.service.id));
    } catch (error) {
      if (request === connectionRequest.current)
        report(error instanceof Error ? error.message : '无法读取连接信息，请刷新重试');
    } finally {
      if (request === connectionRequest.current) setRevealing(false);
    }
  }

  async function retrySync(row: ServiceRow) {
    if (retrying) return;
    setRetrying(true);
    try {
      await retryEngineSync(row.engine.id, session);
      toast({
        id: `engine-sync-${row.engine.id}`,
        type: 'success',
        title: '已提交重试同步请求',
        description: `节点 ${row.node.name} 的 ${row.engine.name} 将重新应用目标配置。`,
      });
      refresh();
    } catch (error) {
      toast({
        id: `engine-sync-${row.engine.id}`,
        type: 'error',
        title: '未能提交重试同步',
        description: error instanceof Error ? error.message : '请核对节点状态后重试。',
      });
    } finally {
      setRetrying(false);
    }
  }

  function openInspector(row: ServiceRow, tab: 'overview' | 'grants' = 'overview') {
    if (selectedId !== row.id) {
      focusRef.current =
        document.activeElement instanceof HTMLElement ? document.activeElement : null;
    }
    const next = new URLSearchParams(params);
    next.set('service', row.id);
    if (tab === 'grants') next.set('tab', tab);
    else next.delete('tab');
    setParams(next, { replace: selectedId === row.id, state: location.state });
  }

  function closeInspector() {
    const next = new URLSearchParams(params);
    next.delete('service');
    next.delete('tab');
    setParams(next, { replace: true, state: location.state });
  }

  function startAddRelay(row: ServiceRow) {
    if (!selected) {
      focusRef.current =
        document.activeElement instanceof HTMLElement ? document.activeElement : null;
    }
    setRelayDraftTarget(row);
  }

  function resetFilters() {
    void setParams(
      patchQuery(params, {
        status: null,
        q: null,
        node: null,
        engine: null,
        access: null,
        pageIndex: null,
      }),
      { replace: true, preventScrollReset: true },
    );
    discardSearch();
  }

  const hasActiveFilter =
    lens !== 'all' || Boolean(query) || node !== 'all' || engine !== 'all' || relayFilter !== 'all';
  const mobileFilterCount =
    (node !== 'all' ? 1 : 0) + (engine !== 'all' ? 1 : 0) + (relayFilter !== 'all' ? 1 : 0);

  const lenses: LensItem<StatusLens>[] = [
    { key: 'all', label: '全部服务', count: counts.all },
    { key: 'running', label: '运行中', count: counts.running, dotClass: 'bg-success' },
    {
      key: 'pending',
      label: '待同步或未发布',
      count: counts.pending,
      dotClass: counts.pending > 0 ? 'bg-warning' : undefined,
    },
    {
      key: 'attention',
      label: '需关注',
      count: counts.attention,
      dotClass: counts.attention > 0 ? 'bg-danger' : undefined,
    },
  ];

  const manageableNodes = useMemo(
    () => current?.nodes.filter((item) => item.can_manage) ?? [],
    [current],
  );
  const nodeOptions = [
    { value: 'all', label: '全部节点' },
    ...(data?.nodes ?? []).map((item) => ({ value: item.id, label: item.name })),
  ];
  const accessOptions = [
    { value: 'all', label: '全部接入' },
    { value: 'relayed', label: '已关联中转' },
    { value: 'direct', label: '仅直连' },
  ];
  const engineOptions = [
    { value: 'all', label: '全部引擎' },
    ...engineNames.map((value) => ({ value, label: value })),
  ];

  return (
    <>
      <LensStrip
        items={lenses}
        activeKey={lens}
        loaded={data !== null}
        label="按运行与同步状态筛选服务"
        onChange={(nextLens) => {
          setLens(nextLens);
        }}
      />

      <div className="space-y-2">
        <div className="flex flex-wrap items-center gap-2.5">
          <div className="min-w-44 flex-1 sm:max-w-72">
            <FilterSearch
              hideLabel
              label="搜索服务"
              placeholder="服务名、节点、端口或关联中转"
              compactPlaceholder="服务、节点或端口"
              value={queryInput}
              onValueChange={setQueryInput}
            />
          </div>

          <div className="hidden flex-wrap items-center gap-2.5 sm:flex">
            <div className="w-40">
              <Select
                hideLabel
                label="节点"
                value={node}
                onValueChange={(value) => {
                  setNode(value);
                }}
                options={nodeOptions}
              />
            </div>
            <div className="w-36">
              <Select
                hideLabel
                label="接入方式"
                value={relayFilter}
                onValueChange={(value) => {
                  setRelayFilter(value as RelayFilter);
                }}
                options={accessOptions}
              />
            </div>
            <SegmentedControl
              label="按引擎筛选"
              value={engine}
              onValueChange={(value) => {
                setEngine(value);
              }}
              options={engineOptions}
            />
          </div>

          <div className="sm:hidden">
            <Drawer open={mobileFilterOpen} onOpenChange={setMobileFilterOpen}>
              <DrawerTrigger asChild>
                <Button variant="secondary">
                  <ListFilter size={15} strokeWidth={1.75} aria-hidden="true" />
                  <span>筛选</span>
                  {mobileFilterCount > 0 && (
                    <Badge size="sm" tone="info" pill>
                      {mobileFilterCount}
                    </Badge>
                  )}
                </Button>
              </DrawerTrigger>
              <DrawerContent
                side="bottom"
                title="筛选代理服务"
                footer={
                  <div className="flex items-center justify-between gap-2">
                    <Button variant="secondary" disabled={!hasActiveFilter} onClick={resetFilters}>
                      清除筛选
                    </Button>
                    <Button onClick={() => setMobileFilterOpen(false)}>完成</Button>
                  </div>
                }
              >
                <div className="space-y-4">
                  <Select
                    label="所属节点"
                    value={node}
                    onValueChange={(value) => {
                      setNode(value);
                    }}
                    options={nodeOptions}
                  />
                  <Select
                    label="接入方式"
                    value={relayFilter}
                    onValueChange={(value) => {
                      setRelayFilter(value as RelayFilter);
                    }}
                    options={accessOptions}
                  />
                  <div className="space-y-1.5">
                    <span className="block text-(length:--text-xs) font-medium text-text-secondary">
                      代理引擎
                    </span>
                    <div className="flex flex-wrap gap-1.5">
                      {engineOptions.map((opt) => (
                        <button
                          key={opt.value}
                          type="button"
                          aria-pressed={engine === opt.value}
                          onClick={() => {
                            setEngine(opt.value);
                          }}
                          className={`rounded-(--radius-control) border-[1px] px-2.5 py-1.5 text-(length:--text-xs) ${
                            engine === opt.value
                              ? 'border-(--table-row-selected-border) bg-(--accent-subtle) font-medium text-foreground'
                              : 'border-border bg-surface text-text-secondary'
                          }`}
                        >
                          {opt.label}
                        </button>
                      ))}
                    </div>
                  </div>
                </div>
              </DrawerContent>
            </Drawer>
          </div>

          <div className="ml-auto flex shrink-0 flex-wrap items-center justify-end gap-2">
            <RefreshButton
              label="刷新服务"
              loading={loading}
              disabled={loading}
              onClick={() => refresh()}
            />
            <Button
              disabled={!manageableNodes.length || !canManage}
              onClick={() => {
                focusRef.current =
                  document.activeElement instanceof HTMLElement ? document.activeElement : null;
                setAdding(true);
              }}
            >
              <Plus size={16} strokeWidth={1.75} aria-hidden="true" />
              添加服务
            </Button>
          </div>
        </div>

        {(Boolean(data?.restricted) || Boolean(data?.managed_relay_count)) && (
          <div className="flex flex-wrap items-center justify-between gap-2 text-(length:--text-xs) text-text-secondary">
            <span>{data?.restricted ? '部分节点的服务受权限限制未显示' : ''}</span>
            {Boolean(data?.managed_relay_count) && (
              <Link
                to="/proxy/relays"
                className="inline-flex items-center gap-1 font-medium text-accent hover:underline"
              >
                另有 {data?.managed_relay_count} 条托管 Realm 规则在中转线路页管理
                <ArrowUpRight size={14} strokeWidth={1.75} aria-hidden="true" />
              </Link>
            )}
          </div>
        )}
      </div>

      <section aria-label="代理服务列表" className="min-w-0 space-y-4">
        {data === null && loading ? (
          <CardGridSkeleton count={6} cols="3col" label="正在读取代理服务" />
        ) : data === null ? (
          <div className="v-card">
            <EmptyStates headingLevel={3} compact variant="unknown" title="代理服务尚未读取" />
          </div>
        ) : rows.length === 0 ? (
          <div className="v-card">
            <EmptyStates
              headingLevel={3}
              compact
              variant={hasActiveFilter ? 'no-results' : 'empty'}
              title={hasActiveFilter ? '没有匹配的服务' : '暂无可查看的服务'}
              action={
                hasActiveFilter ? (
                  <Button variant="secondary" onClick={resetFilters}>
                    <ListFilter size={16} strokeWidth={1.75} aria-hidden="true" />
                    清除筛选
                  </Button>
                ) : undefined
              }
            />
          </div>
        ) : (
          <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
            {rows.map((row, index) => {
              const item = current?.items[index];
              const live = item && serviceRow(item);
              const syncFailed = row.engine.sync_state === 'failed';
              const syncErrorText = live?.engine.sync_error_message
                ? live?.engine.sync_error_message
                : row.engine.sync_error
                  ? engineSyncError(row.engine.sync_error)
                  : '';
              const canRetry = Boolean(
                canManage &&
                  live?.node.can_manage &&
                  row.node.state === 'online' &&
                  syncFailed &&
                  !['unknown', 'degraded'].includes(row.engine.status),
              );
              const canConnect = Boolean(
                row.engine.name !== 'realm' &&
                  (!row.service.shared_users || session.user.role === 'admin') &&
                  row.node.state === 'online' &&
                  row.runtime === '运行中' &&
                  !row.service.pending_delete,
              );
              const revText =
                row.engine.desired_revision !== row.engine.observed_revision
                  ? `r${row.engine.observed_revision}→r${row.engine.desired_revision}`
                  : `r${row.engine.observed_revision}`;
              const relaySummary = row.relay_summary.total ? row.relay_summary : null;
              const relayTone: BadgeTone = relaySummary
                ? relaySummary.attention > 0
                  ? 'danger'
                  : relaySummary.pending > 0
                    ? 'warning'
                    : relaySummary.available > 0
                      ? 'success'
                      : 'neutral'
                : 'neutral';
              const role = relaySummary?.role;
              const relayStatusText = role
                ? landingLabels[role]
                : relaySummary
                  ? relaySummary.attention > 0
                    ? `${relaySummary.attention} 需处理`
                    : relaySummary.pending > 0
                      ? `${relaySummary.pending} 待确认`
                      : `${relaySummary.available} 可用`
                  : '';

              return (
                <article
                  key={row.id}
                  data-card="service"
                  onClick={(event) => {
                    if (shouldHandleCardClick(event)) live && openInspector(live);
                  }}
                  className="flex min-w-0 cursor-pointer flex-col justify-between rounded-(--radius-surface) border-[1px] border-border bg-surface p-4 transition-colors hover:border-border-strong hover:bg-surface-muted/30"
                >
                  <div className="space-y-3">
                    {/* Header */}
                    <div className="flex items-start justify-between gap-2">
                      <div className="min-w-0 flex-1">
                        <button
                          type="button"
                          data-card-interactive="1"
                          disabled={!live}
                          onClick={() => live && openInspector(live)}
                          className="text-left text-(length:--text-sm) font-medium text-foreground hover:text-accent hover:underline wrap-anywhere"
                        >
                          {row.name}
                        </button>
                        <div className="mt-1 flex flex-wrap items-center gap-1.5 text-(length:--text-xs) text-text-secondary">
                          <span>{row.protocol}</span>
                          {row.service.preset_id && (
                            <Badge size="sm" tone="neutral">
                              {row.preset_name ? `预设 ${row.preset_name}` : '预设'}
                            </Badge>
                          )}
                          {(row.service.port_override || row.hasSniOverride) && (
                            <Badge size="sm" tone="info">
                              覆盖
                            </Badge>
                          )}
                        </div>
                      </div>
                      <div className="shrink-0 space-y-1 text-right">
                        <Badge size="sm" dot pill tone={runtimeBadgeTone(row.runtime)}>
                          {row.runtime}
                        </Badge>
                        <p className="text-(length:--text-xs) text-text-secondary tabular-nums">
                          {row.configuration} {revText}
                        </p>
                      </div>
                    </div>

                    {/* Sync error summary */}
                    {syncFailed && syncErrorText && (
                      <div className="flex items-start gap-1.5 rounded-(--radius-control) bg-(--danger-muted) px-2.5 py-1.5 text-(length:--text-xs) text-(--status-negative-text)">
                        <AlertTriangle
                          size={14}
                          strokeWidth={1.75}
                          className="mt-0.5 shrink-0"
                          aria-hidden="true"
                        />
                        <span className="wrap-anywhere">{syncErrorText}</span>
                      </div>
                    )}

                    {/* Primary info block */}
                    <div className="space-y-2 rounded-(--radius-control) border-[1px] border-border-subtle bg-surface-muted/50 p-3 text-(length:--text-xs)">
                      <div className="flex items-center justify-between gap-2">
                        <span className="shrink-0 text-text-secondary">节点与引擎</span>
                        <div className="flex min-w-0 items-center gap-1.5 truncate font-medium">
                          <span data-card-interactive="1" className="min-w-0 truncate">
                            <NodeStatusLink
                              id={row.node.id}
                              name={row.node.name}
                              state={row.node.state}
                              lastSeenAt={row.node.last_seen_at}
                            />
                          </span>
                          <span className="text-text-muted" aria-hidden="true">
                            /
                          </span>
                          <Link
                            to={nodeEnginePath(row.node.id, row.engine.name)}
                            data-card-interactive="1"
                            className="shrink-0 text-text-secondary tabular-nums hover:text-accent hover:underline"
                          >
                            {row.engine.name}
                            {row.engine.version
                              ? ` ${formatSoftwareVersion(row.engine.version)}`
                              : ''}
                          </Link>
                        </div>
                      </div>

                      <div className="flex items-center justify-between gap-2">
                        <span className="shrink-0 text-text-secondary">直连接入</span>
                        <div className="flex min-w-0 items-center gap-1">
                          <span
                            className="truncate font-mono text-foreground tabular-nums"
                            title={`${row.endpoint}（监听 :${row.service.listen_port}）`}
                          >
                            {row.endpoint}
                          </span>
                          {live && row.endpoint !== '未配置' && (
                            <EndpointCopyButton
                              value={row.endpoint}
                              label="直连接入地址"
                              ariaLabel={`复制 ${row.name} 的直连接入地址`}
                            />
                          )}
                        </div>
                      </div>

                      <div className="flex items-center justify-between gap-2">
                        <span className="shrink-0 text-text-secondary">客户授权</span>
                        {row.engine.name === 'realm' ? (
                          <span className="text-text-secondary">独享转发线路</span>
                        ) : row.shared_users_capable ? (
                          <button
                            type="button"
                            data-card-interactive="1"
                            disabled={!live}
                            onClick={() =>
                              live &&
                              openInspector(
                                live,
                                session.user.role === 'admin' ? 'grants' : 'overview',
                              )
                            }
                            className="inline-flex items-center gap-1.5"
                          >
                            {row.authorized_user_count === 0 ? (
                              <Badge size="sm" tone={row.runtime === '运行中' ? 'info' : 'neutral'}>
                                {row.runtime === '运行中' ? '已监听 零客户' : '共享入口'}
                              </Badge>
                            ) : (
                              <Badge
                                size="sm"
                                tone={row.pending_user_count > 0 ? 'warning' : 'success'}
                                className="tabular-nums"
                              >
                                {row.confirmed_user_count} / {row.authorized_user_count} 人已确认
                              </Badge>
                            )}
                          </button>
                        ) : (
                          <span
                            className="truncate text-text-secondary"
                            title={live?.shared_users_unsupported_reason}
                          >
                            服务级凭据
                          </span>
                        )}
                      </div>

                      <div className="flex items-center justify-between gap-2">
                        <span className="shrink-0 text-text-secondary">关联中转</span>
                        {row.engine.name === 'realm' ? (
                          <span className="text-text-secondary">独立转发</span>
                        ) : relaySummary ? (
                          <button
                            type="button"
                            data-card-interactive="1"
                            disabled={!live}
                            onClick={() => live && openInspector(live)}
                            className="inline-flex items-center"
                          >
                            <Badge size="sm" dot pill tone={relayTone}>
                              {relaySummary.total} 条中转，{relayStatusText}
                            </Badge>
                          </button>
                        ) : live?.relay_eligible && canManage ? (
                          <button
                            type="button"
                            data-card-interactive="1"
                            onClick={() => startAddRelay(live)}
                            className="inline-flex items-center gap-1 font-medium text-accent hover:underline"
                          >
                            <Waypoints size={13} strokeWidth={1.75} aria-hidden="true" />
                            添加中转
                          </button>
                        ) : (
                          <span className="text-text-secondary">
                            {row.runtime === '运行中' ? '仅直连' : '发布后可中转'}
                          </span>
                        )}
                      </div>
                    </div>
                  </div>

                  {/* Contextual Footer */}
                  <div className="mt-3 flex flex-wrap items-center justify-between gap-2 border-t-[1px] border-border-subtle pt-2.5">
                    {canRetry ? (
                      <Button
                        size="sm"
                        variant="secondary"
                        data-card-interactive="1"
                        disabled={retrying}
                        onClick={() => live && void retrySync(live)}
                      >
                        <RefreshCw
                          size={14}
                          strokeWidth={1.75}
                          className="text-danger"
                          aria-hidden="true"
                        />
                        重试同步
                      </Button>
                    ) : canConnect ? (
                      <Button
                        size="sm"
                        variant="secondary"
                        data-card-interactive="1"
                        disabled={!live || revealing}
                        onClick={() => live && void reveal(live)}
                      >
                        <Link2 size={14} strokeWidth={1.75} aria-hidden="true" />
                        连接信息
                      </Button>
                    ) : (
                      <Link
                        to={nodeEnginePath(row.node.id, row.engine.name)}
                        data-card-interactive="1"
                        className="inline-flex items-center gap-1 text-(length:--text-xs) text-text-secondary hover:text-foreground"
                      >
                        前往节点管理
                        <ChevronRight size={14} strokeWidth={1.75} aria-hidden="true" />
                      </Link>
                    )}

                    <Button
                      size="sm"
                      variant="ghost"
                      data-card-interactive="1"
                      disabled={!live}
                      onClick={() => live && openInspector(live)}
                    >
                      <Eye size={14} strokeWidth={1.75} aria-hidden="true" />
                      详情
                    </Button>
                  </div>
                </article>
              );
            })}
          </div>
        )}

        {data && (
          <Pagination
            label="代理服务分页"
            page={pageIndex}
            total={data.total}
            pageSize={pageSize}
            maxPageSize={50}
            onPageSizeChange={(size) => write(1, size)}
            onPageChange={(index) => write(index)}
            busy={loading}
          />
        )}
      </section>

      <EngineConnectionsDialog
        engineId={connectionEngine}
        connections={connections}
        relays={connectionRelays}
        online={data?.nodes.find((item) => item.id === connectionNode)?.state === 'online'}
        onClose={() => {
          setConnections(null);
          setConnectionRelays([]);
        }}
        returnFocus={connectionFocus.current}
      />

      <ServiceInspectorDrawer
        service={showServiceDetails ? selected : null}
        refreshingServiceId={
          showServiceDetails && connected && list.invalidatedByWrite ? selectedId : null
        }
        tab={params.get('tab') === 'grants' ? 'grants' : 'overview'}
        onTabChange={(tab) => selected && openInspector(selected, tab)}
        session={session}
        canManage={canManage}
        revealing={revealing}
        retrying={retrying}
        onClose={closeInspector}
        onRevealConnections={(row) => void reveal(row)}
        onRetrySync={(row) => void retrySync(row)}
        onManageNodeEngine={(row) => navigate(nodeEnginePath(row.node.id, row.engine.name))}
        onAddRelay={startAddRelay}
        onPublishRelay={(route) => setRelayReview(route)}
        returnFocus={() => focusRef.current?.focus()}
      />

      {relayDraftTarget && (
        <RelayDraftDrawer
          key={`draft-${relayDraftTarget.id}`}
          initialEntry=""
          engine={relayDraftTarget.engine.id}
          service={relayDraftTarget.service.id}
          returnFocus={() => focusRef.current?.focus()}
          onClose={() => setRelayDraftTarget(null)}
          onSaved={(saved, shouldReview) => {
            setRelayDraftTarget(null);
            if (shouldReview) setRelayReview(saved);
            refresh();
          }}
        />
      )}

      {relayReview && (
        <RelayPublishDialog
          route={relayReview}
          returnFocus={() => focusRef.current?.focus()}
          onClose={() => setRelayReview(null)}
          onSubmitted={() => {
            setRelayReview(null);
            refresh();
          }}
        />
      )}

      <AddServiceDialog
        open={adding}
        nodes={manageableNodes}
        onClose={() => setAdding(false)}
        onContinue={(nodeId, engineName) => {
          setAdding(false);
          void navigate(
            `/nodes/${encodeURIComponent(nodeId)}?tab=engines&engine=${engineName}&create=1`,
          );
        }}
        returnFocus={() => focusRef.current?.focus()}
      />
    </>
  );
}
