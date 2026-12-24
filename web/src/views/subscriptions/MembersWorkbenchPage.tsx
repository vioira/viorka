import {
  AlertTriangle,
  ArrowRight,
  CheckSquare,
  ChevronRight,
  Copy,
  Plus,
  QrCode,
  Tags,
} from 'lucide-react';
import { useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate, useSearchParams } from 'react-router';
import {
  activateMemberSubscription,
  getMemberSubscriptionLink,
  type MemberCategory,
  type MemberTagFilter,
} from '@/api/members';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { useCopyFeedback } from '@/components/arc/lib/use-copy-feedback';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import {
  CardGridSkeleton,
  type LensItem,
  LensStrip,
  shouldHandleCardClick,
} from '@/components/card-kit';
import EmptyStates from '@/components/empty-states';
import { FilterSearch } from '@/components/mobile-filters';
import Pagination from '@/components/pagination';
import { RefreshButton } from '@/components/refresh-button';
import { useListChanges } from '@/hooks/use-list-changes';
import { useOpenListItem } from '@/hooks/use-list-return';
import { useMemberList } from '@/hooks/use-member-list';
import { useMemberTags } from '@/hooks/use-member-tags';
import { useDebouncedSearchParam } from '@/hooks/use-query-choice';
import { useUrlPage } from '@/hooks/use-url-page';
import { formatBytes } from '@/utils/byte-units';
import BatchMemberTagBar from './components/BatchMemberTagBar';
import MemberOnboardDrawer from './components/MemberOnboardDrawer';
import MemberQuickQrDialog from './components/MemberQuickQrDialog';
import MemberTagManagerDrawer from './components/MemberTagManagerDrawer';
import MemberTagPopover from './components/MemberTagPopover';
import { memberStatusBadge, memberTagPillClass } from './components/member-tag-meta';
import { useSubscriptionsContext } from './context';

type MemberCard = NonNullable<ReturnType<typeof useMemberList>['data']>['items'][number];
type LensKey = 'all' | MemberCategory;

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
    <div className="space-y-1.5">
      <div className="flex items-center justify-between gap-2 text-(length:--text-xs)">
        <span className="text-text-secondary">{label}</span>
        <span className="font-medium tabular-nums text-foreground">
          {formatBytes(used)}
          <span className="ml-1 font-normal text-text-secondary">
            / {limit ? formatBytes(limit) : '不限量'}
          </span>
        </span>
      </div>
      <div className="h-1.5 w-full overflow-hidden rounded-full bg-(--usage-track)">
        <div
          className="h-full rounded-full motion-safe:transition-[width] motion-safe:duration-(--duration-standard)"
          style={{ width: `${limit ? pct : used > 0 ? 15 : 0}%`, backgroundColor: color }}
        />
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
  const openItem = useOpenListItem();
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  const { toast } = useToastStack();
  const { copy } = useCopyFeedback();

  // Redirect legacy ?member=<id> links to the dedicated member detail sub-page.
  const legacyMemberId = searchParams.get('member');
  useEffect(() => {
    if (!legacyMemberId) return;
    void navigate(`/subscriptions/members/${encodeURIComponent(legacyMemberId)}`, {
      replace: true,
    });
  }, [legacyMemberId, navigate]);

  const initialLens = searchParams.get('status');
  const lens: LensKey =
    initialLens === 'healthy' ||
    initialLens === 'attention' ||
    initialLens === 'quota' ||
    initialLens === 'inactive'
      ? initialLens
      : 'all';

  const untagged = searchParams.get('untagged') === '1' || searchParams.get('untagged') === 'true';
  const selectedTagIds = useMemo(() => {
    if (untagged) return [];
    const raw = searchParams.get('tags') ?? '';
    return raw
      .split(',')
      .map((id) => id.trim())
      .filter(Boolean);
  }, [searchParams, untagged]);
  const tagMode: 'any' | 'all' = searchParams.get('tag_mode') === 'all' ? 'all' : 'any';

  const tagFilter = useMemo<MemberTagFilter>(
    () => ({ tagIds: selectedTagIds, tagMode, untagged }),
    [selectedTagIds, tagMode, untagged],
  );

  const [query, setQuery, committedQuery] = useDebouncedSearchParam('q', 200, ['pageIndex']);
  const urlPage = useUrlPage(20);
  const list = useMemberList(isAdmin, committedQuery, lens, tagFilter, urlPage);
  const tagCatalog = useMemberTags(isAdmin);
  const allTags = tagCatalog.tags ?? [];

  const [batchMode, setBatchMode] = useState(false);
  const [batchSelectedIds, setBatchSelectedIds] = useState<string[]>([]);
  const [qrMember, setQrMember] = useState<{ id: string; username: string } | null>(null);
  const [busyMemberId, setBusyMemberId] = useState<string | null>(null);

  const linkRead = useRef<AbortController | null>(null);
  const access = list.access;
  useEffect(() => {
    void access;
    setBatchMode(false);
    setBatchSelectedIds([]);
    setQrMember(null);
    return () => linkRead.current?.abort();
  }, [access]);

  const filtered = Boolean(query.trim()) || lens !== 'all' || selectedTagIds.length > 0 || untagged;
  const rows = list.data?.items ?? [];
  const loaded = !!list.data;
  const verified = list.current !== undefined;

  const visibleSelectedMembers = useMemo(() => {
    const selectedSet = new Set(batchSelectedIds);
    return rows.filter((item) => selectedSet.has(item.id));
  }, [batchSelectedIds, rows]);

  function reloadAll(fromFirst = false) {
    if (fromFirst) urlPage.write(1);
    else list.refresh();
    void tagCatalog.refresh();
  }

  useListChanges(list.refresh, isAdmin && !list.revoked, true);

  function setLens(next: LensKey) {
    setSearchParams(
      (prev) => {
        const params = new URLSearchParams(prev);
        if (next === 'all') params.delete('status');
        else params.set('status', next);
        params.delete('pageIndex');
        return params;
      },
      { replace: true },
    );
  }

  function updateTagParams(nextIds: string[], nextUntagged: boolean, nextMode = tagMode) {
    setSearchParams(
      (prev) => {
        const params = new URLSearchParams(prev);
        if (nextUntagged) {
          params.set('untagged', '1');
          params.delete('tags');
          params.delete('tag_mode');
        } else {
          params.delete('untagged');
          if (nextIds.length > 0) {
            params.set('tags', nextIds.join(','));
            if (nextIds.length > 1 && nextMode === 'all') params.set('tag_mode', 'all');
            else params.delete('tag_mode');
          } else {
            params.delete('tags');
            params.delete('tag_mode');
          }
        }
        params.delete('pageIndex');
        return params;
      },
      { replace: true },
    );
  }

  function toggleTagFilter(tagId: string) {
    const next = selectedTagIds.includes(tagId)
      ? selectedTagIds.filter((id) => id !== tagId)
      : [...selectedTagIds, tagId];
    updateTagParams(next, false);
  }

  function clearAllFilters() {
    setQuery('');
    setSearchParams(
      (prev) => {
        const params = new URLSearchParams(prev);
        params.delete('status');
        params.delete('tags');
        params.delete('tag_mode');
        params.delete('untagged');
        params.delete('q');
        params.delete('pageIndex');
        return params;
      },
      { replace: true },
    );
  }

  function openMemberDetail(item: MemberCard) {
    void openItem(`/subscriptions/members/${encodeURIComponent(item.id)}`);
  }

  async function quickCopyLink(item: MemberCard) {
    if (busyMemberId || !item.has_subscription || item.subscription_revoked || item.disabled)
      return;
    setBusyMemberId(item.id);
    const controller = new AbortController();
    linkRead.current = controller;
    try {
      const res = await getMemberSubscriptionLink(item.id, controller.signal);
      if (controller.signal.aborted) return;
      if (!res.url) throw new Error('订阅链接响应缺少链接。');
      if (await copy(res.url)) {
        toast({
          id: 'copy-sub-link',
          type: 'success',
          title: `已复制 ${item.username} 的个人订阅链接`,
        });
      } else {
        toast({
          id: 'copy-sub-link',
          type: 'error',
          title: '未能复制订阅链接',
          description: '请点击二维码按钮或进入配置页手动复制。',
        });
      }
    } catch (error) {
      if (controller.signal.aborted) return;
      toast({
        id: `member-quick-copy-${item.id}`,
        type: 'error',
        title: '未能读取订阅链接',
        description: error instanceof Error ? error.message : '请刷新重试。',
      });
    } finally {
      setBusyMemberId(null);
    }
  }

  async function quickActivateSubscription(item: MemberCard) {
    if (busyMemberId || item.has_subscription || item.disabled) return;
    setBusyMemberId(item.id);
    try {
      const enabledRuleIds = (rules ?? []).filter((r) => r.enabled).map((r) => r.id);
      const res = await activateMemberSubscription(session, item.id, {
        mihomo_port: 7890,
        rule_ids: enabledRuleIds.length ? enabledRuleIds : undefined,
      });
      reloadAll();
      if (res.member.subscription && res.url) {
        openIssued({
          name: res.member.subscription.name,
          url: res.url,
          format_urls: res.format_urls ?? {},
        });
      } else {
        toast({
          id: `activate-sub-${item.id}`,
          type: 'success',
          title: `已为 ${item.username} 开通个人订阅`,
        });
      }
    } catch (error) {
      toast({
        id: `activate-sub-${item.id}`,
        type: 'error',
        title: '未能开通个人订阅',
        description: error instanceof Error ? error.message : '请先确认已有启用的分发规则。',
      });
    } finally {
      setBusyMemberId(null);
    }
  }

  const counts = list.data?.counts ?? { all: 0, healthy: 0, attention: 0, quota: 0, inactive: 0 };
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
        loaded={loaded}
        label="按订阅与额度状态筛选用户"
        onChange={setLens}
      />

      {/* Toolbar */}
      <div className="space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="min-w-48 flex-1 sm:max-w-72">
            <FilterSearch
              compactPlaceholder="用户、邮箱或标签"
              label="搜索订阅用户"
              hideLabel
              placeholder="搜索用户名、邮箱或标签"
              value={query}
              onValueChange={setQuery}
            />
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <Button
              type="button"
              variant={batchMode ? 'primary' : 'secondary'}
              disabled={!verified || rows.length === 0}
              onClick={() => {
                setBatchMode((prev) => {
                  if (prev) setBatchSelectedIds([]);
                  return !prev;
                });
              }}
            >
              <CheckSquare size={15} strokeWidth={1.75} aria-hidden="true" />
              {batchMode ? '退出批量' : '批量打标'}
            </Button>

            <MemberTagManagerDrawer
              session={session}
              tags={allTags}
              loading={tagCatalog.loading}
              onChanged={() => reloadAll()}
              onFilterByTag={(tagId) => updateTagParams([tagId], false)}
            />

            <RefreshButton
              label="刷新订阅用户"
              loading={list.loading}
              disabled={list.loading}
              onClick={() => {
                reloadAll();
                if (!rules) void reloadRules();
                void reloadTemplates();
                void reloadRecoverySummary();
              }}
            />

            <MemberOnboardDrawer
              session={session}
              rules={rules}
              tags={allTags}
              onCreated={(res) => {
                reloadAll(true);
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

        {/* Tag Filter Strip */}
        {(allTags.length > 0 || untagged || selectedTagIds.length > 0) && (
          <div className="flex flex-wrap items-center gap-2">
            <span className="inline-flex shrink-0 items-center gap-1.5 text-(length:--text-xs) text-text-secondary">
              <Tags size={14} strokeWidth={1.75} aria-hidden="true" />
              标签筛选
            </span>
            <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1.5">
              {allTags.map((tag) => {
                const active = !untagged && selectedTagIds.includes(tag.id);
                return (
                  <button
                    key={tag.id}
                    type="button"
                    aria-pressed={active}
                    onClick={() => toggleTagFilter(tag.id)}
                    className={`inline-flex items-center gap-1.5 rounded-full border-[1px] px-2.5 py-1 text-(length:--text-xs) transition-colors ${memberTagPillClass(tag.tone, active)}`}
                  >
                    <span>{tag.name}</span>
                    {typeof tag.member_count === 'number' && (
                      <span className="tabular-nums opacity-75">{tag.member_count}</span>
                    )}
                  </button>
                );
              })}

              <button
                type="button"
                aria-pressed={untagged}
                onClick={() => updateTagParams([], !untagged)}
                className={`inline-flex items-center rounded-full border-[1px] px-2.5 py-1 text-(length:--text-xs) transition-colors ${
                  untagged
                    ? 'border-(--table-row-selected-border) bg-(--accent-subtle) font-medium text-foreground'
                    : 'border-dashed border-border text-text-secondary hover:text-foreground'
                }`}
              >
                无标签
              </button>
            </div>

            {selectedTagIds.length > 1 && !untagged && (
              <div
                role="group"
                aria-label="多标签匹配方式"
                className="inline-flex items-center rounded-(--radius-control) border-[1px] border-border bg-surface p-0.5 text-(length:--text-xs)"
              >
                <button
                  type="button"
                  aria-pressed={tagMode === 'any'}
                  onClick={() => updateTagParams(selectedTagIds, false, 'any')}
                  className={`rounded-(--radius-control) px-2 py-0.5 transition-colors ${
                    tagMode === 'any'
                      ? 'bg-(--accent-subtle) font-medium text-foreground'
                      : 'text-text-secondary hover:text-foreground'
                  }`}
                >
                  匹配任一
                </button>
                <button
                  type="button"
                  aria-pressed={tagMode === 'all'}
                  onClick={() => updateTagParams(selectedTagIds, false, 'all')}
                  className={`rounded-(--radius-control) px-2 py-0.5 transition-colors ${
                    tagMode === 'all'
                      ? 'bg-(--accent-subtle) font-medium text-foreground'
                      : 'text-text-secondary hover:text-foreground'
                  }`}
                >
                  匹配全部
                </button>
              </div>
            )}

            {(selectedTagIds.length > 0 || untagged) && (
              <Button
                type="button"
                size="sm"
                variant="ghost"
                onClick={() => updateTagParams([], false)}
              >
                清除标签
              </Button>
            )}
          </div>
        )}
      </div>

      {/* Main Card Grid */}
      {!loaded && list.loading ? (
        <CardGridSkeleton count={6} cols="3col" label="正在读取订阅用户" />
      ) : !loaded ? (
        <div className="v-card">
          <EmptyStates headingLevel={3} compact variant="unknown" title="订阅用户尚未读取" />
        </div>
      ) : rows.length === 0 && urlPage.pageIndex === 1 && !list.data?.total ? (
        <div className="v-card">
          <EmptyStates
            headingLevel={3}
            compact
            variant={filtered ? 'no-results' : 'empty'}
            title={filtered ? '没有匹配的订阅用户' : '尚未创建订阅用户'}
            description={
              filtered
                ? '请调整搜索词、状态筛选或标签条件。'
                : '新建用户时可配置额度、标签并开通个人订阅。'
            }
            action={
              filtered ? (
                <Button variant="secondary" onClick={clearAllFilters}>
                  清除筛选
                </Button>
              ) : undefined
            }
          />
        </div>
      ) : (
        <section aria-label="订阅用户列表" className="min-w-0 space-y-4">
          <div
            className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4"
            aria-busy={list.loading}
          >
            {rows.map((item, index) => {
              const badgeInfo = memberStatusBadge(item);
              const memberTags = item.tags ?? [];
              const visibleTags = memberTags.slice(0, 3);
              const overflowTagCount = Math.max(0, memberTags.length - 3);
              const selectedBatch = batchSelectedIds.includes(item.id);
              const showRelayBar = item.relay_count > 0 || item.relay_quota.limit_bytes > 0;
              const canCopyLink =
                item.has_subscription && !item.subscription_revoked && !item.disabled;
              const isItemBusy = busyMemberId === item.id;
              const actionDisabled = !verified || (busyMemberId !== null && !isItemBusy);

              return (
                <article
                  key={item.id}
                  data-card="member"
                  onClick={(event) => {
                    if (shouldHandleCardClick(event)) {
                      if (batchMode && verified) {
                        setBatchSelectedIds((prev) =>
                          prev.includes(item.id)
                            ? prev.filter((id) => id !== item.id)
                            : [...prev, item.id],
                        );
                      } else {
                        openMemberDetail(item);
                      }
                    }
                  }}
                  className={`flex min-w-0 cursor-pointer flex-col justify-between rounded-(--radius-surface) border-[1px] p-4 transition-colors sm:p-5 ${
                    selectedBatch
                      ? 'border-(--table-row-selected-border) bg-(--table-row-selected)'
                      : 'border-border bg-surface hover:border-border-strong hover:bg-surface-muted/25'
                  }`}
                >
                  <div className="space-y-3.5">
                    {/* Card Header */}
                    <div className="flex items-start justify-between gap-2.5">
                      <div className="flex min-w-0 flex-1 items-start gap-2.5">
                        {batchMode && (
                          <div className="pt-0.5" data-card-interactive="1">
                            <Checkbox
                              aria-label={`选择用户 ${item.username}`}
                              checked={selectedBatch}
                              disabled={!verified}
                              onCheckedChange={(checked) =>
                                setBatchSelectedIds((prev) =>
                                  checked === true
                                    ? prev.includes(item.id)
                                      ? prev
                                      : [...prev, item.id]
                                    : prev.filter((id) => id !== item.id),
                                )
                              }
                            />
                          </div>
                        )}
                        <div className="min-w-0 flex-1">
                          <button
                            type="button"
                            data-card-interactive="1"
                            onClick={() => openMemberDetail(item)}
                            className="block max-w-full truncate text-left text-(length:--text-base) font-medium text-foreground hover:text-accent hover:underline"
                          >
                            {item.username}
                          </button>
                          <p className="mt-0.5 truncate text-(length:--text-xs) text-text-secondary">
                            {list.current
                              ? list.current.items[index]?.email || '未填写邮箱'
                              : '邮箱待同步'}
                          </p>
                        </div>
                      </div>
                      <Badge size="sm" pill tone={badgeInfo.tone} className="shrink-0">
                        {badgeInfo.label}
                      </Badge>
                    </div>

                    {/* Tag Row */}
                    <div
                      className="flex min-h-6 flex-wrap items-center gap-1.5"
                      data-card-interactive="1"
                    >
                      {visibleTags.map((tag) => {
                        const active = !untagged && selectedTagIds.includes(tag.id);
                        return (
                          <button
                            key={tag.id}
                            type="button"
                            title={`按标签「${tag.name}」筛选`}
                            onClick={() => toggleTagFilter(tag.id)}
                            className={`inline-flex max-w-36 truncate rounded-full border-[1px] px-2 py-0.5 text-(length:--text-xs) transition-colors ${memberTagPillClass(tag.tone, active)}`}
                          >
                            {tag.name}
                          </button>
                        );
                      })}
                      {overflowTagCount > 0 && (
                        <span className="text-(length:--text-xs) tabular-nums text-text-secondary">
                          +{overflowTagCount}
                        </span>
                      )}
                      {verified && (
                        <MemberTagPopover
                          session={session}
                          memberId={item.id}
                          memberName={item.username}
                          memberTags={memberTags}
                          allTags={allTags}
                          onUpdated={list.refresh}
                          onCatalogChanged={() => void tagCatalog.refresh()}
                        />
                      )}
                    </div>

                    {/* Quota Block */}
                    <div className="space-y-2.5 rounded-(--radius-control) border-[1px] border-border-subtle bg-surface-muted/45 p-3">
                      <MiniQuotaBar
                        label="订阅额度"
                        used={item.subscription_quota.used_bytes}
                        limit={item.subscription_quota.limit_bytes}
                        status={item.subscription_quota.status}
                      />
                      {showRelayBar && (
                        <MiniQuotaBar
                          label="中转额度"
                          used={item.relay_quota.used_bytes}
                          limit={item.relay_quota.limit_bytes}
                          status={item.relay_quota.status}
                        />
                      )}
                      <div className="flex flex-wrap items-center justify-between gap-2 border-t-[1px] border-border-subtle pt-1.5 text-(length:--text-xs) tabular-nums text-text-secondary">
                        <span>重置日 每月 {item.subscription_quota.reset_day} 日</span>
                        <span>
                          {item.subscription_quota.expires_at
                            ? `到期 ${item.subscription_quota.expires_at}`
                            : '长期有效'}
                        </span>
                      </div>
                    </div>
                  </div>

                  {/* Card Footer */}
                  <footer className="@container mt-4 space-y-3" data-card-interactive="1">
                    <dl className="grid grid-cols-[1fr_auto_1fr] gap-2 text-(length:--text-xs) tabular-nums text-text-secondary">
                      <div className="space-y-1">
                        <dt>可导出服务</dt>
                        <dd className="text-(length:--text-sm) font-medium text-foreground">
                          {item.has_subscription ? (
                            <>
                              {item.service_available}
                              <span className="ml-1 font-normal text-text-secondary">
                                / {item.service_total}
                              </span>
                            </>
                          ) : (
                            '未开通'
                          )}
                        </dd>
                      </div>
                      <div className="space-y-1 text-center">
                        <dt>独享中转</dt>
                        <dd className="text-(length:--text-sm) font-medium text-foreground">
                          {item.relay_count}
                        </dd>
                      </div>
                      <div className="space-y-1 text-right">
                        <dt>最近拉取</dt>
                        <dd className="text-(length:--text-sm)">
                          {item.last_access ? (
                            <time
                              dateTime={item.last_access.at}
                              className="font-medium text-foreground"
                            >
                              {new Date(item.last_access.at).toLocaleDateString('zh-CN')}
                            </time>
                          ) : (
                            '暂无记录'
                          )}
                        </dd>
                      </div>
                    </dl>

                    <div className="flex items-center gap-2 border-t-[1px] border-border-subtle pt-3">
                      {canCopyLink ? (
                        <>
                          <Button
                            type="button"
                            size="sm"
                            variant="ghost"
                            loading={isItemBusy}
                            disabled={actionDisabled}
                            aria-label={`复制 ${item.username} 的个人订阅链接`}
                            onClick={() => void quickCopyLink(item)}
                          >
                            <Copy size={16} strokeWidth={1.75} aria-hidden="true" />
                            复制链接
                          </Button>
                          <Button
                            type="button"
                            size="sm"
                            variant="ghost"
                            disabled={!verified}
                            aria-haspopup="dialog"
                            aria-label={`查看 ${item.username} 的订阅二维码`}
                            onClick={() => setQrMember({ id: item.id, username: item.username })}
                          >
                            <QrCode size={16} strokeWidth={1.75} aria-hidden="true" />
                            <span className="hidden @min-[19rem]:inline">二维码</span>
                          </Button>
                        </>
                      ) : !item.has_subscription && !item.disabled ? (
                        <Button
                          type="button"
                          size="sm"
                          variant="secondary"
                          className="enabled:border-text-muted/85!"
                          loading={isItemBusy}
                          disabled={actionDisabled}
                          aria-label={`为 ${item.username} 开通订阅`}
                          onClick={() => void quickActivateSubscription(item)}
                        >
                          <Plus size={13} strokeWidth={1.75} aria-hidden="true" />
                          开通订阅
                        </Button>
                      ) : null}
                      <Button
                        type="button"
                        size="sm"
                        variant="secondary"
                        className="ml-auto border-text-muted/85!"
                        aria-label={`配置 ${item.username} 的订阅`}
                        onClick={() => openMemberDetail(item)}
                      >
                        配置
                        <ChevronRight size={14} strokeWidth={1.75} aria-hidden="true" />
                      </Button>
                    </div>
                  </footer>
                </article>
              );
            })}
          </div>

          {loaded && (
            <div className="pt-1">
              <Pagination
                label="订阅用户分页"
                page={urlPage.pageIndex}
                total={list.data?.total ?? 0}
                busy={list.loading}
                onPageChange={(page) => urlPage.write(page)}
                pageSize={urlPage.pageSize}
                onPageSizeChange={(size) => urlPage.write(1, size)}
              />
            </div>
          )}
        </section>
      )}

      {batchMode && verified && (
        <BatchMemberTagBar
          session={session}
          selectedMembers={visibleSelectedMembers}
          visibleCount={rows.length}
          allTags={allTags}
          onSelectAllVisible={() => setBatchSelectedIds(rows.map((r) => r.id))}
          onClearSelection={() => setBatchSelectedIds([])}
          onExitBatchMode={() => {
            setBatchMode(false);
            setBatchSelectedIds([]);
          }}
          onApplied={() => reloadAll()}
        />
      )}

      <MemberQuickQrDialog member={qrMember} onClose={() => setQrMember(null)} />
    </div>
  );
}
