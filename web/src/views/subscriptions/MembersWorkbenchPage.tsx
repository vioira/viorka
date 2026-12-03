import { AlertTriangle, ArrowRight, RefreshCw } from 'lucide-react';
import { useCallback, useEffect, useRef, useState } from 'react';
import { useNavigate, useSearchParams } from 'react-router';
import {
  getMember,
  type MemberCategory,
  type MemberDetail,
  type MemberSummary,
} from '@/api/members';
import { bytes } from '@/api/monitoring';
import { Badge, type BadgeTone } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { SearchField } from '@/components/arc/search-field/search-field';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { type LensItem, LensStrip } from '@/components/card-kit';
import EmptyStates from '@/components/empty-states';
import InitialSkeleton from '@/components/initial-skeleton';
import Pagination from '@/components/pagination';
import { useServerEvent } from '@/hooks/realtime';
import { cursorListPageSizes } from '@/hooks/use-cursor-list';
import { useMemberList } from '@/hooks/use-member-list';
import MemberOnboardDrawer from './components/MemberOnboardDrawer';
import MemberWorkspace from './components/MemberWorkspace';
import { useSubscriptionsContext } from './context';

type LensKey = 'all' | MemberCategory;

function memberBadge(item: MemberSummary): { label: string; tone: BadgeTone } {
  if (item.disabled) return { label: '账号禁用', tone: 'danger' };
  if (!item.has_subscription) return { label: '未开通订阅', tone: 'neutral' };
  if (item.subscription_revoked) return { label: '链接已吊销', tone: 'warning' };
  if (item.subscription_quota.status === 'exhausted')
    return { label: '订阅额度耗尽', tone: 'danger' };
  if (item.subscription_quota.status === 'expired') return { label: '已到期', tone: 'danger' };
  if (item.service_pending > 0)
    return { label: `${item.service_pending} 项待确认`, tone: 'warning' };
  if (item.service_attention > 0)
    return { label: `${item.service_attention} 项异常`, tone: 'danger' };
  return { label: '正常', tone: 'success' };
}

function MiniQuotaBar({
  label,
  used,
  limit,
  status,
}: {
  label: string;
  used: number;
  limit: number;
  status: string;
}) {
  const pct = limit ? Math.min(100, Math.round((used / limit) * 100)) : 0;
  const color =
    status !== 'active' ? 'var(--danger)' : pct >= 85 ? 'var(--warning)' : 'var(--accent)';
  return (
    <div className="space-y-1">
      <div className="flex items-center justify-between gap-2 text-(length:--text-xs)">
        <span className="text-text-secondary">{label}</span>
        <span className="tabular-nums text-foreground">
          {bytes(used)} / {limit ? bytes(limit) : '不限量'}
        </span>
      </div>
      <div className="h-1.5 w-full overflow-hidden rounded-full bg-(--usage-track)">
        <div className="h-full rounded-full" style={{ width: `${pct}%`, backgroundColor: color }} />
      </div>
    </div>
  );
}

export default function MembersWorkbenchPage() {
  const {
    session,
    isAdmin,
    rules,
    pendingRecoveryCount,
    reloadRules,
    reloadTemplates,
    reloadRecoverySummary,
    openIssued,
  } = useSubscriptionsContext();
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  const { toast } = useToastStack();

  const initialLens = searchParams.get('status');
  const lens: LensKey =
    initialLens === 'healthy' ||
    initialLens === 'attention' ||
    initialLens === 'quota' ||
    initialLens === 'inactive'
      ? initialLens
      : 'all';
  const selectedId = searchParams.get('member') ?? '';

  const [query, setQuery] = useState('');
  const list = useMemberList(isAdmin, query, lens);
  const filtered = Boolean(query.trim()) || lens !== 'all';
  const [detail, setDetail] = useState<MemberDetail | null>(null);
  const [loadingDetail, setLoadingDetail] = useState(false);
  const [mobileDetailOpen, setMobileDetailOpen] = useState(Boolean(selectedId));
  const [reloadTick, setReloadTick] = useState(0);

  const detailAbort = useRef<AbortController | null>(null);

  const effectiveSelectedId = selectedId || list.items[0]?.id || '';

  function reloadList(fromFirst = false) {
    void list.refresh(fromFirst);
    setReloadTick((value) => value + 1);
  }

  const loadDetail = useCallback(
    async (id: string) => {
      if (!isAdmin || !id) {
        setDetail(null);
        return;
      }
      detailAbort.current?.abort();
      const controller = new AbortController();
      detailAbort.current = controller;
      setLoadingDetail(true);
      try {
        const result = await getMember(id, controller.signal);
        if (!controller.signal.aborted) setDetail(result);
      } catch (error) {
        if (!controller.signal.aborted) {
          toast({
            id: `member-detail-${id}`,
            type: 'error',
            title: '未能读取用户工作台',
            description: error instanceof Error ? error.message : '请刷新重试。',
          });
        }
      } finally {
        if (!controller.signal.aborted) setLoadingDetail(false);
      }
    },
    [isAdmin, toast],
  );

  useEffect(() => {
    void reloadTick;
    void loadDetail(effectiveSelectedId);
    return () => detailAbort.current?.abort();
  }, [effectiveSelectedId, loadDetail, reloadTick]);

  useServerEvent(
    (event) => {
      if (!isAdmin) return;
      if (
        event.type === 'ready' ||
        (event.type === 'change' && ['engines', 'tasks', 'recovery'].includes(event.change.kind))
      ) {
        reloadList();
      }
    },
    isAdmin
      ? [
          { kind: 'engines', all: true },
          { kind: 'tasks', all: true },
          { kind: 'recovery', all: true },
        ]
      : [],
  );

  function setLens(next: LensKey) {
    setSearchParams(
      (prev) => {
        const params = new URLSearchParams(prev);
        if (next === 'all') params.delete('status');
        else params.set('status', next);
        return params;
      },
      { replace: true },
    );
  }

  function selectMember(id: string) {
    setSearchParams(
      (prev) => {
        const params = new URLSearchParams(prev);
        params.set('member', id);
        return params;
      },
      { replace: true },
    );
    setMobileDetailOpen(true);
  }

  const counts = list.counts ?? { all: 0, healthy: 0, attention: 0, quota: 0, inactive: 0 };
  const lenses: LensItem<LensKey>[] = [
    { key: 'all', label: '全部订阅用户', count: counts.all },
    { key: 'healthy', label: '正常分发', count: counts.healthy, dotClass: 'bg-success' },
    {
      key: 'attention',
      label: '待确认或异常',
      count: counts.attention,
      dotClass: counts.attention > 0 ? 'bg-warning' : undefined,
    },
    {
      key: 'quota',
      label: '额度耗尽或到期',
      count: counts.quota,
      dotClass: counts.quota > 0 ? 'bg-danger' : undefined,
    },
    { key: 'inactive', label: '未开通或已停用', count: counts.inactive },
  ];

  const rows = list.items;

  if (!isAdmin) {
    return (
      <EmptyStates
        variant="forbidden"
        title="需要管理员权限"
        description="仅管理员可管理订阅用户、个人订阅链接与服务授权。"
      />
    );
  }

  return (
    <div className="min-w-0 space-y-5">
      {pendingRecoveryCount > 0 && (
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-(--radius-control) border-[1px] border-(--warning) bg-(--warning-muted) px-4 py-3">
          <div className="flex min-w-0 items-center gap-2.5 text-(length:--text-sm)">
            <AlertTriangle
              size={16}
              strokeWidth={1.75}
              className="shrink-0 text-(--warning)"
              aria-hidden="true"
            />
            <span>
              当前有 <span className="font-medium tabular-nums">{pendingRecoveryCount}</span>{' '}
              个托管引擎等待恢复核对或公网入口确认，相关服务暂不下发。
            </span>
          </div>
          <Button
            size="sm"
            variant="secondary"
            onClick={() => void navigate('/subscriptions/recovery')}
          >
            前往恢复核对
            <ArrowRight size={14} strokeWidth={1.75} aria-hidden="true" />
          </Button>
        </div>
      )}

      <LensStrip
        items={lenses}
        activeKey={lens}
        loaded={list.loaded}
        label="按订阅与额度状态筛选用户"
        onChange={setLens}
      />

      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="min-w-48 flex-1 sm:max-w-72">
          <SearchField
            label="搜索订阅用户"
            hideLabel
            placeholder="搜索用户名或邮箱"
            value={query}
            onValueChange={setQuery}
          />
        </div>
        <div className="flex flex-wrap items-center gap-2.5">
          <Button
            type="button"
            variant="secondary"
            loading={list.loading}
            disabled={list.loading}
            onClick={() => {
              reloadList();
              if (!rules) void reloadRules();
              void reloadTemplates();
              void reloadRecoverySummary();
            }}
          >
            <RefreshCw size={16} strokeWidth={1.75} aria-hidden="true" />
            刷新
          </Button>
          <MemberOnboardDrawer
            session={session}
            rules={rules}
            onCreated={(res) => {
              selectMember(res.member.id);
              setDetail(res.member);
              reloadList(true);
              if (res.member.subscription && res.url) {
                openIssued({
                  name: res.member.subscription.name,
                  url: res.url,
                  format_urls: res.format_urls ?? {},
                });
              } else {
                toast({
                  id: `member-onboard-${res.member.id}`,
                  type: 'success',
                  title: `已创建用户 ${res.member.username}`,
                });
              }
            }}
          />
        </div>
      </div>

      {!list.loaded && list.loading ? (
        <div className="v-card">
          <InitialSkeleton label="正在读取订阅用户" lines={6} />
        </div>
      ) : !list.loaded ? (
        <div className="v-card">
          <EmptyStates headingLevel={3} compact variant="unknown" title="订阅用户尚未读取" />
        </div>
      ) : rows.length === 0 && list.page === 1 && !list.hasNext && !selectedId ? (
        <div className="v-card">
          <EmptyStates
            headingLevel={3}
            compact
            variant={filtered ? 'no-results' : 'empty'}
            title={filtered ? '没有匹配的订阅用户' : '尚未创建订阅用户'}
            description={
              filtered
                ? '请调整搜索词或切换上方状态筛选。'
                : '点击“新建用户并开通”即可一步建立普通用户、额度与个人订阅。'
            }
            action={
              filtered ? (
                <Button
                  variant="secondary"
                  onClick={() => {
                    setQuery('');
                    setLens('all');
                  }}
                >
                  清除筛选
                </Button>
              ) : undefined
            }
          />
        </div>
      ) : (
        <div className="grid grid-cols-1 items-start gap-5 lg:grid-cols-12">
          {/* Left Master List */}
          <section
            aria-label="订阅用户列表"
            className={`min-w-0 overflow-hidden rounded-(--radius-panel) border-[1px] border-border bg-surface lg:col-span-5 ${
              mobileDetailOpen ? 'hidden lg:block' : 'block'
            }`}
          >
            <ul className="divide-y divide-border-subtle" aria-busy={list.loading}>
              {rows.length === 0 && (
                <li className="p-4 text-(length:--text-sm) text-text-secondary">
                  此页暂无匹配的订阅用户
                </li>
              )}
              {rows.map((item) => {
                const active = item.id === effectiveSelectedId;
                const badgeInfo = memberBadge(item);
                return (
                  <li key={item.id}>
                    <button
                      type="button"
                      onClick={() => selectMember(item.id)}
                      className={`w-full space-y-3 border-l-2 p-4 text-left transition-colors ${
                        active
                          ? 'border-l-accent bg-(--accent-subtle)'
                          : 'border-l-transparent hover:bg-surface-muted/40'
                      }`}
                    >
                      <div className="flex items-start justify-between gap-2">
                        <div className="min-w-0">
                          <div className="flex flex-wrap items-center gap-2">
                            <span className="truncate text-(length:--text-sm) font-medium text-foreground">
                              {item.username}
                            </span>
                            {item.relay_count > 0 && (
                              <span className="text-(length:--text-xs) text-text-secondary">
                                含 {item.relay_count} 条独享中转
                              </span>
                            )}
                          </div>
                          <p className="truncate text-(length:--text-xs) text-text-secondary">
                            {item.email || '未填写邮箱'}
                          </p>
                        </div>
                        <Badge size="sm" tone={badgeInfo.tone} className="shrink-0">
                          {badgeInfo.label}
                        </Badge>
                      </div>

                      <div className="space-y-2">
                        <MiniQuotaBar
                          label="订阅额度"
                          used={item.subscription_quota.used_bytes}
                          limit={item.subscription_quota.limit_bytes}
                          status={item.subscription_quota.status}
                        />
                        {(item.relay_count > 0 || item.relay_quota.limit_bytes > 0) && (
                          <MiniQuotaBar
                            label="中转额度"
                            used={item.relay_quota.used_bytes}
                            limit={item.relay_quota.limit_bytes}
                            status={item.relay_quota.status}
                          />
                        )}
                      </div>

                      <div className="flex items-center justify-between gap-2 border-t-[1px] border-border-subtle pt-2.5 text-(length:--text-xs) text-text-secondary">
                        <span className="tabular-nums">
                          {item.has_subscription
                            ? `服务 ${item.service_available} / ${item.service_total} 可用`
                            : '尚未开通个人订阅'}
                        </span>
                        <span className="tabular-nums">
                          {item.last_access
                            ? `最近拉取 ${new Date(item.last_access.at).toLocaleDateString()}`
                            : '暂无拉取'}
                        </span>
                      </div>
                    </button>
                  </li>
                );
              })}
            </ul>
            {(list.hasNext || list.page > 1) && (
              <div className="border-t border-border-subtle px-3 py-2">
                <Pagination
                  label="订阅用户分页"
                  page={list.page}
                  hasNext={list.hasNext}
                  busy={list.loading}
                  onPageChange={list.goToPage}
                  pageSize={{
                    value: list.pageSize,
                    options: cursorListPageSizes,
                    onChange: list.changePageSize,
                  }}
                />
              </div>
            )}
          </section>

          {/* Right Detail Workspace */}
          <section
            aria-label="用户订阅工作台"
            className={`min-w-0 overflow-hidden rounded-(--radius-panel) border-[1px] border-border bg-surface lg:col-span-7 ${
              mobileDetailOpen ? 'block' : 'hidden lg:block'
            }`}
          >
            {detail && detail.id === effectiveSelectedId ? (
              <MemberWorkspace
                key={detail.id}
                member={detail}
                rules={rules}
                session={session}
                onUpdated={(next) => setDetail(next)}
                onReloadList={reloadList}
                onBackMobile={() => setMobileDetailOpen(false)}
              />
            ) : loadingDetail ? (
              <div className="p-5">
                <InitialSkeleton label="正在读取用户工作台" lines={6} />
              </div>
            ) : (
              <div className="p-10 text-center text-(length:--text-sm) text-text-secondary">
                请选择左侧订阅用户查看详情。
              </div>
            )}
          </section>
        </div>
      )}
    </div>
  );
}
