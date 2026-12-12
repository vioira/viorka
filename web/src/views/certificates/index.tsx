import { Eye, FolderSync, ListFilter, Settings2, Upload } from 'lucide-react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useLocation, useOutletContext, useSearchParams } from 'react-router';
import type { Session } from '@/api/auth';
import {
  type CertificateDetail,
  type CertificateScannerStatus,
  type CertificateSource,
  type CertificateSummary,
  certificateExpiry,
  certificateSourceLabel,
  formatCalendarDate,
  formatShortDate,
  getCertificateScanner,
  listCertificates,
  runCertificateScan,
  shortFingerprint,
  summarizeDeploymentProgress,
} from '@/api/certificates';
import { listAllNodes, type NodeListItem } from '@/api/nodes';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import { Select } from '@/components/arc/select/select';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import DataTable, { type DataColumn } from '@/components/data-table';
import { FilterSearch, MobileFilters } from '@/components/mobile-filters';
import Pagination from '@/components/pagination';
import { RefreshButton } from '@/components/refresh-button';
import { useServerEvent } from '@/hooks/realtime';
import { usePageList } from '@/hooks/use-page-list';
import { useDebouncedSearchParam, useQueryChoice } from '@/hooks/use-query-choice';
import { useUrlPage } from '@/hooks/use-url-page';
import CertificateDetailDrawer from './components/CertificateDetailDrawer';
import CertificateUploadDialog from './components/CertificateUploadDialog';
import ScannerSettingsDialog from './components/ScannerSettingsDialog';

type SourceFilter = 'all' | CertificateSource;
type StatusFilter = 'all' | 'issue' | 'expiring';

type CertificateRow = {
  id: string;
  name: string;
  domainsText: string;
  issuer: string;
  notAfter: string;
  source: CertificateSource;
  latestVersion: number;
  progressRatio: number;
  cert: CertificateSummary;
};

export default function CertificatesPage() {
  const session = useOutletContext<Session>();
  const { state } = useLocation();
  const [searchParams, setSearchParams] = useSearchParams();
  const { toast, dismiss } = useToastStack();
  const isAdmin = session.user.role === 'admin';

  const [scanner, setScanner] = useState<CertificateScannerStatus | null>(null);
  const [scanning, setScanning] = useState(false);
  const [nodes, setNodes] = useState<NodeListItem[] | null>(null);

  const [query, setQuery, urlQuery] = useDebouncedSearchParam('q', 200, ['pageIndex']);
  const [sourceFilter, setSourceFilter] = useQueryChoice<SourceFilter>(
    'source',
    'all',
    ['all', 'manual', 'directory'],
    ['pageIndex'],
  );
  const [statusFilter, setStatusFilter] = useQueryChoice<StatusFilter>(
    'status',
    'all',
    ['all', 'issue', 'expiring'],
    ['pageIndex'],
  );
  const search = urlQuery.trim();
  const urlPage = useUrlPage(50);

  const [inspectId, setInspectId] = useState<string | null>(null);
  const [savedDetail, setSavedDetail] = useState<CertificateDetail | null>(null);
  const [uploadState, setUploadState] = useState<{
    open: boolean;
    mode: 'create' | 'version';
    target: CertificateSummary | null;
  }>({ open: false, mode: 'create', target: null });
  const [scannerOpen, setScannerOpen] = useState(false);

  const requestedUpload = isAdmin && searchParams.get('upload') === '1';
  const requestedCertId = searchParams.get('cert') ?? '';
  useEffect(() => {
    if (!requestedUpload && !requestedCertId) return;
    if (requestedUpload) {
      setUploadState({ open: true, mode: 'create', target: null });
    }
    if (requestedCertId) {
      setInspectId(requestedCertId);
    }
    setSearchParams(
      (current) => {
        if (!current.has('upload') && !current.has('cert')) return current;
        const next = new URLSearchParams(current);
        next.delete('upload');
        next.delete('cert');
        return next;
      },
      { replace: true, preventScrollReset: true, state },
    );
  }, [requestedUpload, requestedCertId, setSearchParams, state]);

  const scannerAbortRef = useRef<AbortController | null>(null);
  const nodesAbortRef = useRef<AbortController | null>(null);
  const focusRef = useRef<HTMLElement[]>([]);

  const restoreFocus = useCallback(() => {
    const previous = focusRef.current.pop();
    if (previous?.isConnected) previous.focus();
  }, []);

  const captureFocus = useCallback(() => {
    if (document.activeElement instanceof HTMLElement)
      focusRef.current.push(document.activeElement);
  }, []);

  const fetchPage = useCallback(
    async (pageIndex: number, signal: AbortSignal, limit: number) => {
      const page = await listCertificates(
        {
          pageIndex,
          pageSize: limit,
          query: search,
          source: sourceFilter === 'all' ? '' : sourceFilter,
          status: statusFilter === 'all' ? '' : statusFilter,
        },
        signal,
      );
      return page;
    },
    [search, sourceFilter, statusFilter],
  );
  const list = usePageList({
    enabled: true,
    fetchPage,
    defaultPageSize: 50,
    errorMessage: '请刷新证书列表重试。',
    urlPage,
  });
  const { refresh: loadCertificates, error: loadError, loading } = list;
  const items = list.loaded ? list.items : null;
  useEffect(() => {
    if (loadError)
      toast({
        id: 'certificates-load',
        type: 'error',
        title: '未能读取证书列表',
        description: loadError,
        action: { label: '重新加载', onClick: list.retry },
      });
    else dismiss('certificates-load');
  }, [loadError, list.retry, toast, dismiss]);

  const loadScanner = useCallback(async () => {
    scannerAbortRef.current?.abort();
    const abort = new AbortController();
    scannerAbortRef.current = abort;
    try {
      const result = await getCertificateScanner(abort.signal);
      if (!abort.signal.aborted) setScanner(result);
    } catch (error) {
      if (!abort.signal.aborted) {
        toast({
          id: 'certificates-scanner-load',
          type: 'error',
          title: '未能读取目录扫描状态',
          description: error instanceof Error ? error.message : '请刷新重试。',
        });
      }
    }
  }, [toast]);

  const loadNodes = useCallback(async () => {
    if (!isAdmin) return;
    nodesAbortRef.current?.abort();
    const abort = new AbortController();
    nodesAbortRef.current = abort;
    try {
      const list = await listAllNodes(abort.signal, false);
      if (!abort.signal.aborted) setNodes(list);
    } catch (error) {
      if (!abort.signal.aborted)
        toast({
          id: 'certificate-node-list',
          type: 'error',
          title: '未能读取可授权节点',
          description: error instanceof Error ? error.message : '请刷新列表重试。',
        });
    }
  }, [isAdmin, toast]);

  const loadAll = useCallback(async () => {
    await Promise.all([loadCertificates(), loadScanner(), loadNodes()]);
  }, [loadCertificates, loadScanner, loadNodes]);

  useServerEvent(
    (event) => {
      if (
        event.type === 'ready' ||
        (event.type === 'change' && event.change.kind === 'certificate.scan.completed')
      ) {
        void loadAll();
      } else if (event.type === 'change' && event.change.kind === 'certificate.updated') {
        void loadCertificates();
        void loadScanner();
      } else if (event.type === 'change' && event.change.kind === 'nodes') {
        void loadNodes();
      } else if (event.type === 'change' && event.change.kind === 'node' && event.change.node) {
        const updated = event.change.node;
        setNodes((previous) => {
          const known = previous?.find((node) => node.id === updated.id);
          if (
            !previous ||
            (known?.name === updated.name &&
              known.state === updated.state &&
              known.certificate_capable === updated.certificate_capable)
          )
            return previous;
          return known
            ? previous.map((node) => (node.id === updated.id ? updated : node))
            : [...previous, updated];
        });
      } else if (
        event.type === 'change' &&
        (event.change.kind === 'certificate.scanner.updated' ||
          event.change.kind === 'certificate.alerts.updated')
      ) {
        void loadScanner();
      }
    },
    [
      { kind: 'certificate.updated', all: true },
      { kind: 'certificate.scan.completed', all: true },
      { kind: 'certificate.scanner.updated', all: true },
      { kind: 'certificate.alerts.updated', all: true },
      ...(isAdmin
        ? [
            { kind: 'nodes' as const, all: true },
            { kind: 'node' as const, all: true },
          ]
        : []),
    ],
  );

  useEffect(() => {
    void loadScanner();
    return () => scannerAbortRef.current?.abort();
  }, [loadScanner]);
  useEffect(() => {
    void loadNodes();
    return () => nodesAbortRef.current?.abort();
  }, [loadNodes]);

  async function handleRunScan() {
    if (!isAdmin || scanning) return;
    setScanning(true);
    try {
      const run = await runCertificateScan(session);
      toast({
        id: 'certificates-scan-run',
        type: run.failed_count > 0 ? 'warning' : 'success',
        title: run.failed_count > 0 ? '目录扫描完成（存在校验失败）' : '目录扫描完成',
        description: `检查 ${run.total_dirs} 组证书，更新 ${run.updated_count} 组，无变化 ${run.unchanged_count} 组，失败 ${run.failed_count} 组。`,
      });
      await loadAll();
    } catch (error) {
      toast({
        id: 'certificates-scan-run-err',
        type: 'error',
        title: '目录扫描执行失败',
        description: error instanceof Error ? error.message : '请检查只读证书目录配置后重试。',
      });
    } finally {
      setScanning(false);
    }
  }

  const rows = useMemo<CertificateRow[]>(() => {
    return (items ?? []).map((cert) => ({
      id: cert.id,
      name: cert.name,
      domainsText: cert.domains.join(' '),
      issuer: cert.issuer,
      notAfter: cert.not_after,
      source: cert.source,
      latestVersion: cert.latest_version,
      progressRatio: summarizeDeploymentProgress(cert.deployment_summary).ratio,
      cert,
    }));
  }, [items]);

  const hasFilter = Boolean(query) || sourceFilter !== 'all' || statusFilter !== 'all';

  const latestRun = scanner?.recent_runs[0];
  const latestRunSummary = latestRun
    ? `${latestRun.status === 'failed' ? '扫描失败，' : ''}共 ${latestRun.total_dirs} 组，更新 ${latestRun.updated_count}，无变化 ${latestRun.unchanged_count}，失败 ${latestRun.failed_count}`
    : '暂无扫描记录';

  const columns: DataColumn<CertificateRow>[] = [
    {
      key: 'name',
      label: '证书名称',
      sortable: true,
      render: (_, row) => (
        <div className="min-w-0 space-y-1 wrap-anywhere">
          <button
            type="button"
            className="text-left font-medium text-foreground hover:text-accent hover:underline"
            onClick={() => {
              captureFocus();
              setInspectId(row.id);
            }}
          >
            {row.cert.name}
          </button>
          <div className="flex flex-wrap items-center gap-1.5 text-(length:--text-xs) tabular-nums text-text-secondary">
            <span>授权 {row.cert.granted_node_count} 台节点</span>
            {row.cert.last_scan_error && (
              <Badge size="sm" tone="danger">
                扫描失败
              </Badge>
            )}
          </div>
        </div>
      ),
    },
    {
      key: 'domainsText',
      label: '覆盖域名',
      sortable: false,
      mobileRole: 'wide',
      render: (_, row) => (
        <div className="min-w-0 space-y-0.5 font-mono text-(length:--text-xs) text-foreground wrap-anywhere">
          {row.cert.domains.slice(0, 3).map((domain) => (
            <div key={domain}>{domain}</div>
          ))}
          {row.cert.domains.length > 3 && (
            <div className="text-text-secondary">+{row.cert.domains.length - 3} 个域名</div>
          )}
        </div>
      ),
    },
    {
      key: 'issuer',
      label: '签发者',
      sortable: true,
      render: (_, row) => (
        <span className="text-(length:--text-xs) text-foreground wrap-anywhere">
          {row.cert.issuer || '未知'}
        </span>
      ),
    },
    {
      key: 'notAfter',
      label: '到期时间',
      sortable: true,
      render: (_, row) => (
        <div className="space-y-1 tabular-nums">
          <div className="font-mono text-(length:--text-xs) text-foreground">
            {formatCalendarDate(row.cert.not_after)}
          </div>
          <Badge size="sm" tone={certificateExpiry(row.cert).tone}>
            {certificateExpiry(row.cert).label}
          </Badge>
        </div>
      ),
    },
    {
      key: 'source',
      label: '来源',
      sortable: true,
      render: (_, row) => (
        <div className="space-y-1">
          <Badge size="sm" tone={row.cert.source === 'directory' ? 'info' : 'neutral'}>
            {certificateSourceLabel(row.cert.source)}
          </Badge>
          {row.cert.source_dir_key && (
            <div className="font-mono text-(length:--text-xs) text-text-secondary">
              {row.cert.source_dir_key}/
            </div>
          )}
        </div>
      ),
    },
    {
      key: 'latestVersion',
      label: '最新版本',
      sortable: true,
      render: (_, row) => (
        <div className="space-y-1 tabular-nums">
          <div className="flex flex-wrap items-center gap-1.5">
            <Badge size="sm" tone="neutral">
              v{row.cert.latest_version}
            </Badge>
            {row.cert.target_version < row.cert.latest_version && (
              <Badge size="sm" tone="warning">
                未部署
              </Badge>
            )}
          </div>
          <div className="font-mono text-(length:--text-xs) text-text-secondary">
            {shortFingerprint(row.cert.latest_fingerprint)}
          </div>
        </div>
      ),
    },
    {
      key: 'progressRatio',
      label: '部署进度',
      sortable: true,
      render: (_, row) => {
        const summary = summarizeDeploymentProgress(row.cert.deployment_summary);
        return (
          <div className="min-w-32 space-y-1.5 tabular-nums">
            <Badge size="sm" tone={summary.tone}>
              {summary.label}
            </Badge>
            {row.cert.deployment_summary.total_nodes > 0 && (
              <div className="h-1.5 w-full overflow-hidden rounded-full border-[1px] border-border-subtle bg-surface-muted">
                <div
                  className={`h-full ${
                    summary.tone === 'danger'
                      ? 'bg-danger'
                      : summary.tone === 'warning'
                        ? 'bg-warning'
                        : 'bg-success'
                  }`}
                  style={{ width: `${summary.ratio}%` }}
                />
              </div>
            )}
          </div>
        );
      },
    },
    {
      key: 'id',
      label: '操作',
      sortable: false,
      mobileRole: 'actions',
      render: (_, row) => (
        <div className="flex flex-wrap items-center justify-end gap-1.5">
          <Button
            type="button"
            size="sm"
            variant="secondary"
            onClick={() => {
              captureFocus();
              setInspectId(row.id);
            }}
          >
            <Eye size={14} strokeWidth={1.75} aria-hidden="true" />
            详情
          </Button>
          {isAdmin && row.cert.source === 'manual' && (
            <Button
              type="button"
              size="sm"
              variant="secondary"
              onClick={() => {
                captureFocus();
                setUploadState({ open: true, mode: 'version', target: row.cert });
              }}
            >
              上传新版
            </Button>
          )}
        </div>
      ),
    },
  ];

  return (
    <div className="min-w-0 space-y-5">
      {/* Directory import and daily scan bar */}
      <section
        aria-label="目录导入与每日扫描"
        className="rounded-(--radius-surface) border-[1px] border-border bg-surface p-4"
      >
        <div className="flex flex-col gap-3 lg:flex-row lg:items-center lg:justify-between">
          <div className="min-w-0 space-y-1.5">
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="text-(length:--text-sm) font-medium text-foreground">
                目录导入与每日扫描
              </h2>
              {scanner ? (
                scanner.configured ? (
                  <Badge size="sm" tone={scanner.enabled ? 'success' : 'neutral'}>
                    {scanner.enabled
                      ? `每日 ${scanner.daily_time} 自动扫描（${scanner.timezone}）`
                      : '定时扫描已暂停'}
                  </Badge>
                ) : (
                  <Badge size="sm" tone="neutral">
                    未配置只读目录
                  </Badge>
                )
              ) : (
                <Badge size="sm" tone="neutral">
                  状态未知
                </Badge>
              )}
            </div>

            <div className="flex flex-wrap items-center gap-x-5 gap-y-1 text-(length:--text-xs) tabular-nums text-text-secondary">
              {scanner?.configured && (
                <span className="min-w-0 wrap-anywhere">
                  只读目录：<code className="font-mono text-foreground">{scanner.directory}</code>
                </span>
              )}
              <span>
                上次扫描：
                <span className="text-foreground">
                  {scanner ? formatShortDate(scanner.last_scan_at) : '未知'}
                </span>
              </span>
              <span>
                下次扫描：
                <span className="text-foreground">
                  {scanner?.enabled && scanner.configured
                    ? formatShortDate(scanner.next_scan_at)
                    : scanner
                      ? '未计划'
                      : '未知'}
                </span>
              </span>
              {scanner?.configured && <span>最近结果：{latestRunSummary}</span>}
            </div>
          </div>

          <div className="flex shrink-0 flex-wrap items-center gap-2">
            <Button
              type="button"
              variant="secondary"
              loading={scanning}
              disabled={!isAdmin || !scanner?.configured || scanning}
              onClick={() => void handleRunScan()}
            >
              <FolderSync size={15} strokeWidth={1.75} aria-hidden="true" />
              立即扫描
            </Button>
            <Button
              type="button"
              variant="secondary"
              disabled={!scanner}
              onClick={() => {
                captureFocus();
                setScannerOpen(true);
              }}
            >
              <Settings2 size={15} strokeWidth={1.75} aria-hidden="true" />
              扫描设置与记录
            </Button>
          </div>
        </div>
      </section>

      {/* Filter & primary action bar */}
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-3">
        <div className="grid w-full min-w-0 grid-cols-[minmax(0,1fr)_auto] items-center gap-2 sm:flex sm:gap-3 sm:w-auto sm:flex-auto sm:basis-max sm:flex-row sm:flex-wrap sm:items-center">
          <div className="w-full min-w-0 sm:max-w-72 sm:flex-[1_1_14rem]">
            <FilterSearch
              hideLabel
              label="搜索证书"
              placeholder="名称、覆盖域名、签发者或子目录"
              compactPlaceholder="名称或域名"
              value={query}
              onValueChange={setQuery}
            />
          </div>
          <MobileFilters
            title="筛选证书"
            count={Number(sourceFilter !== 'all') + Number(statusFilter !== 'all')}
            onReset={() => urlPage.write(1, urlPage.pageSize, { source: null, status: null })}
          >
            {(inDrawer) => {
              const FilterControl = inDrawer ? Select : SegmentedControl;
              return (
                <>
                  <FilterControl
                    label="按来源筛选"
                    value={sourceFilter}
                    onValueChange={(value) => setSourceFilter(value as SourceFilter)}
                    options={[
                      { value: 'all', label: '全部来源' },
                      { value: 'directory', label: '目录导入' },
                      { value: 'manual', label: '手动上传' },
                    ]}
                  />
                  <FilterControl
                    label="按状态筛选"
                    value={statusFilter}
                    onValueChange={(value) => setStatusFilter(value as StatusFilter)}
                    options={[
                      { value: 'all', label: '全部状态' },
                      { value: 'issue', label: '待部署或异常' },
                      { value: 'expiring', label: '临近到期' },
                    ]}
                  />
                </>
              );
            }}
          </MobileFilters>
        </div>

        <div className="flex max-w-full flex-wrap items-center gap-2 sm:ml-auto">
          <RefreshButton
            label="刷新列表"
            loading={loading}
            disabled={loading}
            onClick={() => void loadAll()}
          />
          <Button
            type="button"
            disabled={!isAdmin}
            onClick={() => {
              captureFocus();
              setUploadState({ open: true, mode: 'create', target: null });
            }}
          >
            <Upload size={15} strokeWidth={1.75} aria-hidden="true" />
            上传证书
          </Button>
        </div>
      </div>

      {/* Certificate list table */}
      <section aria-label="证书列表" className="min-w-0 space-y-4">
        <DataTable
          caption="证书列表"
          columns={columns}
          rows={rows}
          rowKey="id"
          loading={loading}
          loaded={items !== null}
          error={items === null ? loadError : ''}
          onRetry={list.retry}
          columnControls={{
            storageKey: 'viorka.columns.certificates',
            alwaysVisible: ['name', 'id'],
          }}
          unknownMessage="证书列表尚未读取"
          emptyMessage={hasFilter || list.hasPrevious ? '本页没有匹配的证书' : '尚未导入或上传证书'}
          emptyState={{
            variant: hasFilter ? 'no-results' : 'empty',
            action: hasFilter ? (
              <Button
                type="button"
                variant="secondary"
                onClick={() => {
                  setQuery('');
                  urlPage.write(1, urlPage.pageSize, {
                    q: null,
                    source: null,
                    status: null,
                  });
                }}
              >
                <ListFilter size={15} strokeWidth={1.75} aria-hidden="true" />
                清除筛选
              </Button>
            ) : undefined,
          }}
        />

        {list.loaded && (
          <Pagination
            label="证书分页"
            page={list.page}
            total={list.total}
            onPageChange={list.goToPage}
            busy={list.loading}
            pageSize={list.pageSize}
            onPageSizeChange={list.changePageSize}
          />
        )}
      </section>

      <section
        aria-label="证书告警"
        className="space-y-3 rounded-(--radius-surface) border border-border bg-surface p-4"
      >
        <h2 className="text-(length:--text-sm) font-medium text-foreground">证书告警记录</h2>
        {scanner?.recent_alerts?.length ? (
          <ul className="divide-y divide-border-subtle">
            {scanner.recent_alerts.map((alert) => (
              <li key={alert.id} className="space-y-1 py-2 text-(length:--text-xs)">
                <div className="flex flex-wrap items-center gap-2">
                  <Badge size="sm" tone={alert.state === 'recovery' ? 'success' : 'warning'}>
                    {alert.state === 'recovery' ? '已恢复' : '已触发'}
                  </Badge>
                  <span className="font-medium text-foreground wrap-anywhere">{alert.title}</span>
                  <time
                    dateTime={alert.updated_at}
                    className="ml-auto tabular-nums text-text-secondary"
                  >
                    {formatShortDate(alert.updated_at)}
                  </time>
                </div>
                <p className="wrap-anywhere text-text-secondary">{alert.message}</p>
              </li>
            ))}
          </ul>
        ) : (
          <p className="text-(length:--text-xs) text-text-secondary">
            {scanner?.recent_alerts ? '暂无证书告警。' : '尚未读取证书告警。'}
          </p>
        )}
      </section>

      <CertificateDetailDrawer
        certificateId={inspectId}
        savedDetail={savedDetail}
        session={session}
        canManage={isAdmin}
        nodes={nodes}
        onClose={() => setInspectId(null)}
        onUploadVersion={(cert) => {
          captureFocus();
          setUploadState({ open: true, mode: 'version', target: cert });
        }}
        onChanged={() => void loadCertificates()}
        returnFocus={restoreFocus}
      />

      <CertificateUploadDialog
        open={uploadState.open}
        mode={uploadState.mode}
        target={uploadState.target}
        session={session}
        nodes={nodes}
        onClose={() => setUploadState((previous) => ({ ...previous, open: false }))}
        onSaved={(detail) => {
          void loadCertificates();
          if (inspectId === detail.certificate.id) {
            setSavedDetail(detail);
          }
        }}
        returnFocus={restoreFocus}
      />

      <ScannerSettingsDialog
        open={scannerOpen}
        scanner={scanner}
        canManage={isAdmin}
        session={session}
        onClose={() => setScannerOpen(false)}
        onUpdated={setScanner}
        onRefresh={loadScanner}
        returnFocus={restoreFocus}
      />
    </div>
  );
}
