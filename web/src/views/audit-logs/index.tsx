import { Download, Eye, X } from 'lucide-react';
import { useEffect, useMemo, useState } from 'react';
import { useOutletContext, useSearchParams } from 'react-router';
import { type AuditQueryFilters, type AuditRecord, listAuditLogs } from '@/api/audit';
import type { Session } from '@/api/auth';
import { Button } from '@/components/arc/button/button';
import { Input } from '@/components/arc/input/input';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import { Select } from '@/components/arc/select/select';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import HistoryCleanupSettings from '@/components/history-cleanup-settings';
import { FilterSearch, MobileFilters } from '@/components/mobile-filters';
import Pagination from '@/components/pagination';
import { RefreshButton } from '@/components/refresh-button';
import { patchQuery, useDebouncedSearchParam, useQueryChoice } from '@/hooks/use-query-choice';
import { useUrlPage } from '@/hooks/use-url-page';
import AuditTable from './components/AuditTable';
import { auditCsv } from './export';

const VALID_KINDS = new Set(['all', 'user', 'system']);

const AUDIT_ACTION_OPTIONS = [
  { value: 'all', label: '全部动作分类' },
  { value: 'node.', label: '节点管理' },
  { value: 'engine.', label: '引擎与服务' },
  { value: 'certificate.', label: '证书管理' },
  { value: 'relay.', label: '中转转发' },
  { value: 'subscription.', label: '订阅分发' },
  { value: 'user.', label: '账号权限' },
  { value: 'session.', label: '登录会话' },
  { value: 'settings.', label: '系统设置' },
  { value: 'task.', label: '任务操作' },
] as const;

const AUDIT_RESOURCE_OPTIONS = [
  { value: 'all', label: '全部对象类型' },
  { value: 'node', label: '节点' },
  { value: 'engine', label: '代理引擎' },
  { value: 'certificate', label: '集中证书' },
  { value: 'relay', label: '中转转发' },
  { value: 'protocol_preset', label: '协议配置' },
  { value: 'outbound', label: '出口配置' },
  { value: 'subscription', label: '订阅' },
  { value: 'subscription_rule', label: '订阅规则' },
  { value: 'subscription_template', label: '订阅模板' },
  { value: 'user', label: '用户与成员' },
  { value: 'session', label: '登录会话' },
  { value: 'task', label: '任务' },
  { value: 'settings', label: '系统设置' },
  { value: 'backup', label: '备份快照' },
  { value: 'notification_channel', label: '告警通道' },
] as const;

const VALID_ACTIONS = new Set<string>(
  AUDIT_ACTION_OPTIONS.filter((item) => item.value !== 'all').map((item) => item.value),
);
const VALID_RESOURCES = new Set<string>(
  AUDIT_RESOURCE_OPTIONS.filter((item) => item.value !== 'all').map((item) => item.value),
);

const AUDIT_WINDOWS = ['all', '1h', '24h', '7d', '30d'] as const;
type AuditWindow = (typeof AUDIT_WINDOWS)[number];
const AUDIT_WINDOW_LABELS: Record<AuditWindow, string> = {
  all: '全部时间',
  '1h': '近 1 小时',
  '24h': '近 24 小时',
  '7d': '近 7 天',
  '30d': '近 30 天',
};
const AUDIT_WINDOW_MS: Record<Exclude<AuditWindow, 'all'>, number> = {
  '1h': 60 * 60 * 1000,
  '24h': 24 * 60 * 60 * 1000,
  '7d': 7 * 24 * 60 * 60 * 1000,
  '30d': 30 * 24 * 60 * 60 * 1000,
};

export default function AuditLogsPage() {
  const { toast } = useToastStack();
  const session = useOutletContext<Session>();
  const admin = session.user.role === 'admin';
  const [searchParams, setSearchParams] = useSearchParams();
  const rawKind = searchParams.get('kind') ?? 'all';
  const urlKind = VALID_KINDS.has(rawKind) ? rawKind : 'all';
  const { pageIndex, pageSize, write } = useUrlPage(50);
  const rawAction = searchParams.get('action') ?? '';
  const urlAction = VALID_ACTIONS.has(rawAction) ? rawAction : '';
  const rawResource = searchParams.get('resource') ?? '';
  const urlResource = VALID_RESOURCES.has(rawResource) ? rawResource : '';
  const [urlWindow, setUrlWindow] = useQueryChoice<AuditWindow>('window', 'all', AUDIT_WINDOWS, [
    'pageIndex',
  ]);
  const [searchInput, setSearchInput, urlQ, discardSearchDraft] = useDebouncedSearchParam(
    'q',
    200,
    ['pageIndex'],
  );
  const [actorInput, setActorInput, urlActor, discardActorDraft] = useDebouncedSearchParam(
    'actor',
    200,
    ['pageIndex'],
  );
  const [windowAnchor, setWindowAnchor] = useState(() => Date.now());

  const since = useMemo(
    () =>
      urlWindow === 'all' ? '' : new Date(windowAnchor - AUDIT_WINDOW_MS[urlWindow]).toISOString(),
    [urlWindow, windowAnchor],
  );

  const [records, setRecords] = useState<AuditRecord[]>([]);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(true);
  const [loaded, setLoaded] = useState(false);
  const [error, setError] = useState('');
  const [revision, setRevision] = useState(0);

  const cleanActor = urlActor.trim();
  const cleanQ = urlQ.trim();
  const hasAnyFilter =
    urlKind !== 'all' ||
    Boolean(
      cleanActor ||
        urlAction ||
        urlResource ||
        urlWindow !== 'all' ||
        cleanQ ||
        actorInput.trim() ||
        searchInput.trim(),
    );

  useEffect(() => {
    void revision;
    if (!admin) {
      setLoading(false);
      return;
    }
    const controller = new AbortController();
    setLoading(true);
    setError('');
    const filters: AuditQueryFilters = {
      actor: cleanActor,
      action: urlAction,
      resource_type: urlResource,
      q: cleanQ,
      since,
    };
    listAuditLogs(urlKind, pageIndex, controller.signal, pageSize, filters)
      .then((result) => {
        if (controller.signal.aborted) return;
        setRecords(result.items);
        setTotal(result.total);
        setLoaded(true);
      })
      .catch((e) => {
        if (!controller.signal.aborted)
          setError(e instanceof Error ? e.message : '无法读取审计日志，请重试。');
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [
    admin,
    urlKind,
    pageIndex,
    pageSize,
    cleanActor,
    urlAction,
    urlResource,
    cleanQ,
    since,
    revision,
  ]);
  function refresh() {
    if (urlWindow !== 'all') setWindowAnchor(Date.now());
    setRevision((n) => n + 1);
  }
  function updateSelectParam(key: 'action' | 'resource', value: string) {
    write(1, pageSize, { [key]: value === 'all' ? null : value });
  }
  function handleWindowChange(value: string) {
    const chosen = AUDIT_WINDOWS.find((item) => item === value) ?? 'all';
    setWindowAnchor(Date.now());
    setUrlWindow(chosen);
  }
  function clearAllFilters() {
    discardSearchDraft();
    discardActorDraft();
    setSearchParams(
      (current) =>
        patchQuery(current, {
          kind: null,
          after: null,
          actor: null,
          action: null,
          resource: null,
          window: null,
          q: null,
        }),
      { replace: true, preventScrollReset: true },
    );
  }
  function exportCsv() {
    let url: string | undefined;
    try {
      url = URL.createObjectURL(new Blob([auditCsv(records)], { type: 'text/csv;charset=utf-8' }));
      const link = document.createElement('a');
      link.href = url;
      link.download = `viorka-audit-${urlKind}.csv`;
      link.click();
      toast({
        type: 'success',
        title: `已生成 ${records.length} 条当前页记录的 CSV 并发起下载。`,
      });
    } catch {
      toast({
        type: 'error',
        title: '无法生成 CSV，请重试或检查浏览器的下载设置。',
      });
    } finally {
      if (url) {
        const downloadUrl = url;
        setTimeout(() => URL.revokeObjectURL(downloadUrl), 1000);
      }
    }
  }
  return (
    <>
      {!admin && <p className="text-text-secondary">仅管理员可查看实例审计日志。</p>}
      <div className="space-y-2">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <fieldset
            disabled={!admin || loading}
            className="min-w-0 max-w-full overflow-x-auto disabled:opacity-50"
          >
            <SegmentedControl
              label="筛选审计日志"
              value={urlKind}
              onValueChange={(value) => {
                if (admin && !loading && value !== urlKind) {
                  write(1, pageSize, { kind: value === 'all' ? null : value });
                }
              }}
              options={[
                { value: 'all', label: '全部' },
                { value: 'user', label: '用户操作' },
                { value: 'system', label: '系统事件' },
              ]}
            />
          </fieldset>
          <div className="ml-auto flex flex-wrap items-center justify-end gap-2">
            {admin && <HistoryCleanupSettings scope="audit-logs" session={session} />}
            {admin && pageIndex > 1 && !!error && (
              <Button variant="secondary" onClick={() => write(1, pageSize)}>
                返回第一页
              </Button>
            )}
            {admin && hasAnyFilter && (
              <Button variant="secondary" disabled={loading} onClick={clearAllFilters}>
                <X size={16} aria-hidden="true" />
                清除筛选
              </Button>
            )}
            <RefreshButton
              label="刷新日志"
              loading={loading}
              disabled={!admin || loading}
              onClick={refresh}
            />
            <Button
              variant="secondary"
              onClick={exportCsv}
              disabled={!admin || loading || !!error || !loaded || !records.length}
            >
              <Download size={16} aria-hidden="true" />
              导出当前页 CSV
            </Button>
          </div>
        </div>
        {admin && (
          <div className="grid grid-cols-[minmax(0,1fr)_auto] gap-2 sm:gap-2.5 sm:grid-cols-2 xl:grid-cols-[minmax(0,1fr)_180px_170px_170px_144px]">
            <FilterSearch
              label="搜索审计记录 ID、操作者、动作或对象"
              hideLabel
              placeholder="搜索记录 ID、动作或对象…"
              compactPlaceholder="ID、动作或对象"
              value={searchInput}
              onValueChange={setSearchInput}
            />
            <MobileFilters
              title="筛选审计记录"
              count={
                [actorInput.trim(), urlAction, urlResource, urlWindow !== 'all'].filter(Boolean)
                  .length
              }
              onReset={() => {
                discardActorDraft();
                write(1, pageSize, { actor: null, action: null, resource: null, window: null });
              }}
            >
              {(inDrawer) => (
                <>
                  <Input
                    label="按操作者筛选"
                    hideLabel={!inDrawer}
                    placeholder="按操作者或 ID 筛选…"
                    value={actorInput}
                    onChange={(event) => setActorInput(event.target.value)}
                  />
                  <Select
                    label="按动作分类筛选"
                    hideLabel={!inDrawer}
                    value={urlAction || 'all'}
                    options={[...AUDIT_ACTION_OPTIONS]}
                    onValueChange={(value) => updateSelectParam('action', value)}
                  />
                  <Select
                    label="按对象类型筛选"
                    hideLabel={!inDrawer}
                    value={urlResource || 'all'}
                    options={[...AUDIT_RESOURCE_OPTIONS]}
                    onValueChange={(value) => updateSelectParam('resource', value)}
                  />
                  <Select
                    label="按时间窗口筛选"
                    hideLabel={!inDrawer}
                    value={urlWindow}
                    options={AUDIT_WINDOWS.map((value) => ({
                      value,
                      label: AUDIT_WINDOW_LABELS[value],
                    }))}
                    onValueChange={handleWindowChange}
                  />
                </>
              )}
            </MobileFilters>
          </div>
        )}
        {loaded && error && (
          <p role="status" className="text-(length:--text-xs) text-text-secondary">
            尚未同步最新日志
          </p>
        )}
      </div>
      <section
        aria-label="审计记录"
        className="min-w-0 sm:rounded-(--radius-surface) sm:border-[1px] sm:border-border sm:bg-surface sm:p-5"
      >
        <AuditTable
          loaded={!admin || loaded}
          loading={loading}
          emptyState={{
            variant: !admin ? 'forbidden' : hasAnyFilter ? 'no-results' : 'empty',
            action:
              admin && hasAnyFilter ? (
                <Button variant="secondary" disabled={loading} onClick={clearAllFilters}>
                  <Eye size={16} aria-hidden="true" />
                  查看全部日志
                </Button>
              ) : undefined,
          }}
          records={records}
          error={error}
          onRetry={refresh}
          emptyMessage={
            !admin ? '需要管理员权限' : hasAnyFilter ? '没有匹配的审计记录' : '暂无审计记录'
          }
        />
      </section>
      {admin && loaded && (
        <Pagination
          label="审计日志分页"
          page={pageIndex}
          total={total}
          pageSize={pageSize}
          onPageSizeChange={(size) => write(1, size)}
          onPageChange={(index) => write(index)}
          busy={loading || !!error}
        />
      )}
    </>
  );
}
