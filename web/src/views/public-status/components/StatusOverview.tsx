import { AlertTriangle, Info } from 'lucide-react';
import { type ReactNode, useCallback, useEffect, useMemo, useState } from 'react';
import { useSearchParams } from 'react-router';
import type { StatusNode, StatusPage } from '@/api/public-status';
import { Button } from '@/components/arc/button/button';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/arc/popover/popover';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import { Select } from '@/components/arc/select/select';
import { CountryFlag } from '@/components/country-flag';
import EmptyStates from '@/components/empty-states';
import { FilterSearch, MobileFilters } from '@/components/mobile-filters';
import { useMobileViewport } from '@/hooks/use-mobile-viewport';
import { GB, MB, TB } from '@/utils/byte-units';
import { bytes, rentalValue, speed, statusFullFresh } from '../format';
import NodeCard from './NodeCard';
import PublicStatusTable from './PublicStatusTable';
import RenewalReminder from './RenewalReminder';

const PUBLIC_STATUS_SEARCH_KEY = 'viorka.public-status.search';
const VALID_SORTS = new Set(['default', 'name', 'bandwidth', 'expiry']);

function isAbnormalStatusNode(n: StatusNode, now: number): boolean {
  if (!n.online) return true;
  return Boolean(
    (n.fast && Date.parse(n.fast.expires_at) <= now) || (n.full && !statusFullFresh(n, now)),
  );
}

function total<T>(items: T[], read: (v: T) => number | null) {
  let value = 0,
    count = 0;
  for (const row of items) {
    const n = read(row);
    if (n != null) {
      value += n;
      count++;
    }
  }
  return { value, count };
}
const summaryCard =
  'relative min-w-0 min-h-[100px] sm:min-h-28 flex flex-col justify-between gap-2 rounded-(--radius-surface) border border-border bg-surface p-3 sm:p-4 tabular-nums';
function Summary({
  showBilling,
  nodes,
  rates,
  now,
}: {
  showBilling: boolean;
  nodes: StatusNode[];
  rates: StatusPage['rates'];
  now: number;
}) {
  const fresh = nodes.filter(
    (n) => n.fast && Date.parse(n.fast.expires_at) > now && n.fast.rx != null && n.fast.tx != null,
  );
  const rx = total(fresh, (n) => n.fast?.rx ?? null).value,
    tx = total(fresh, (n) => n.fast?.tx ?? null).value;
  const measured = nodes.flatMap((n) => (n.lifetime ? [n.lifetime] : []));
  const inbound = measured.reduce((v, n) => v + BigInt(n.rx), 0n),
    outbound = measured.reduce((v, n) => v + BigInt(n.tx), 0n);
  const value = total(nodes, (n) => rentalValue(n, rates, now));
  const dates = new Set<string>();
  for (const n of nodes) {
    if (
      !n.price ||
      Number(n.price) === 0 ||
      n.currency === 'CNY' ||
      !n.expires ||
      Date.parse(n.expires) <= now
    )
      continue;
    for (const c of ['CNY', n.currency]) {
      const date = rates.quotes?.[c]?.date;
      if (date) dates.add(date);
    }
  }
  const online = nodes.filter((n) => n.online).length;
  const amount = inbound + outbound;
  return (
    <section aria-label="当前筛选范围汇总" className="space-y-3">
      <div
        className={`grid gap-2.5 sm:gap-3 ${showBilling ? 'grid-cols-2 lg:grid-cols-4' : 'grid-cols-2 sm:grid-cols-3 max-sm:[&>article:last-child]:col-span-2'}`}
      >
        <article className={summaryCard}>
          <span className="text-(length:--text-xs) font-medium text-text-secondary">在线节点</span>
          <strong className="text-(length:--text-2xl) font-medium">
            {online}
            <small className="ml-1 text-(length:--text-sm) text-text-secondary">
              / {nodes.length}
            </small>
          </strong>
          <div
            aria-hidden
            className={`mt-auto h-1.5 overflow-hidden rounded-full ${nodes.length ? 'bg-danger' : 'bg-border'}`}
          >
            <div
              className="h-full bg-success"
              style={{ width: `${nodes.length ? (online * 100) / nodes.length : 0}%` }}
            />
          </div>
        </article>
        <Stat
          label="实时带宽"
          action={
            <Popover>
              <PopoverTrigger asChild>
                <Button
                  variant="ghost"
                  aria-label="分级依据"
                  className="size-10! min-h-0! p-0! sm:size-7.5!"
                >
                  <Info size={15} />
                </Button>
              </PopoverTrigger>
              <PopoverContent
                align="end"
                aria-label="汇总分级"
                className="space-y-2 text-(length:--text-sm)"
              >
                <h2 className="font-medium">汇总分级</h2>
                <p>实时带宽为上下行之和。0 B/s 为空闲，低于 1 MB/s 为轻载，达到 1 MB/s 为活跃。</p>
                <p>
                  累计流量以 100 GB 和 1 TB 为中度、重度起点。
                  {showBilling && '剩余租期估值按 1,000 元和 10,000 元分档。'}
                </p>
              </PopoverContent>
            </Popover>
          }
          formatted={speed(rx + tx)}
          known={fresh.length > 0}
          context={
            <span className="inline-flex flex-wrap gap-x-2">
              <span className="whitespace-nowrap">
                <span aria-hidden>↑ </span>
                <span className="sr-only">上行 </span>
                {fresh.length ? speed(tx) : '—'}
              </span>
              <span className="whitespace-nowrap">
                <span aria-hidden>↓ </span>
                <span className="sr-only">下行 </span>
                {fresh.length ? speed(rx) : '—'}
              </span>
            </span>
          }
          grade={
            !nodes.length
              ? '暂无读数'
              : fresh.length < nodes.length
                ? `有读数 ${fresh.length}/${nodes.length}`
                : rx + tx === 0
                  ? '空闲'
                  : rx + tx < MB
                    ? '轻载'
                    : '活跃'
          }
        />
        <Stat
          label="累计流量"
          formatted={bytes(amount)}
          known={measured.length > 0}
          compactContext={`↑ ${measured.length ? bytes(outbound) : '—'}　↓ ${measured.length ? bytes(inbound) : '—'}`}
          context={`出站 ${measured.length ? bytes(outbound) : '—'}，入站 ${measured.length ? bytes(inbound) : '—'}`}
          grade={
            !nodes.length
              ? '暂无读数'
              : measured.length < nodes.length
                ? `有记录 ${measured.length}/${nodes.length}`
                : measured.some((m) => m.partial)
                  ? '记录不完整'
                  : amount >= TB
                    ? '重度'
                    : amount >= 100 * GB
                      ? '中度'
                      : '轻度'
          }
        />
        {showBilling && (
          <Stat
            label="资产概览"
            action={<RenewalReminder nodes={nodes} now={now} />}
            formatted={value.value.toLocaleString('zh-CN', { style: 'currency', currency: 'CNY' })}
            known={value.count > 0}
            context={
              dates.size ? `汇率日期 ${[...dates].sort().join('、')}` : '剩余租期估值（人民币）'
            }
            grade={
              !nodes.length
                ? '暂无读数'
                : value.count < nodes.length
                  ? `${nodes.length - value.count} 台未计入`
                  : value.value >= 10000
                    ? '万元及以上'
                    : value.value >= 1000
                      ? '千元及以上'
                      : '千元以下'
            }
          />
        )}
      </div>
    </section>
  );
}
function Stat({
  label,
  formatted,
  action,
  known,
  context,
  compactContext,
  grade,
}: {
  label: string;
  formatted: string;
  action?: ReactNode;
  known: boolean;
  context: ReactNode;
  compactContext?: string;
  grade: string;
}) {
  return (
    <article className={summaryCard}>
      <div className="flex items-center justify-between gap-1 text-(length:--text-xs) font-medium text-text-secondary">
        <span>{label}</span>
        <span className="absolute top-0.5 right-1.5 sm:top-2 sm:right-3">{action}</span>
      </div>
      <strong
        className={`wrap-anywhere text-(length:--text-2xl) font-medium leading-tight ${label === '实时带宽' && known ? 'text-(--status-warning-text)' : ''}`}
      >
        {known ? formatted.split(' ')[0] : '—'}{' '}
        <small className="text-(length:--text-sm) font-medium text-text-secondary">
          {known ? formatted.split(' ').slice(1).join(' ') : ''}
        </small>
      </strong>
      <div className="flex flex-wrap items-end justify-between gap-1 text-(length:--text-xs) text-text-secondary">
        <span className={compactContext ? 'sr-only sm:not-sr-only' : undefined}>{context}</span>
        {compactContext && (
          <span className="sm:hidden" aria-hidden>
            {compactContext.split('　').map((value) => (
              <span key={value} className="mr-1 inline-block whitespace-nowrap">
                {value}
              </span>
            ))}
          </span>
        )}
        <strong className="font-medium text-(--accent-strong)">{grade}</strong>
      </div>
    </article>
  );
}
export default function StatusOverview({
  page,
  now,
  preview = false,
}: {
  page: StatusPage;
  now: number;
  preview?: boolean;
}) {
  const mobile = useMobileViewport();
  const [searchParams, setSearchParams] = useSearchParams();
  const [localState, setLocalState] = useState<{
    group: string | null;
    country: string | null;
    sort: string;
    query: string;
    abnormal: boolean;
    view: 'cards' | 'table';
  }>({
    group: null,
    country: null,
    sort: 'default',
    query: '',
    abnormal: false,
    view: 'cards',
  });

  const group = preview ? localState.group : searchParams.get('group') || null;
  const country = preview ? localState.country : searchParams.get('country');
  const rawSort = preview ? localState.sort : (searchParams.get('sort') ?? 'default');
  const sort = VALID_SORTS.has(rawSort) ? rawSort : 'default';
  const urlQuery = preview ? localState.query : (searchParams.get('q') ?? '');
  const abnormalOnly = preview ? localState.abnormal : searchParams.get('abnormal') === '1';
  const view: 'cards' | 'table' = preview
    ? localState.view
    : searchParams.get('view') === 'table'
      ? 'table'
      : 'cards';

  const [queryInput, setQueryInput] = useState(urlQuery);
  useEffect(() => {
    setQueryInput(urlQuery);
  }, [urlQuery]);

  const updateUrlParams = useCallback(
    (
      patch: Partial<{
        group: string | null;
        country: string | null;
        sort: string;
        query: string;
        abnormal: boolean;
        view: 'cards' | 'table';
      }>,
    ) => {
      if (preview) {
        setLocalState((prev) => ({
          ...prev,
          ...(patch.group !== undefined ? { group: patch.group } : {}),
          ...(patch.country !== undefined ? { country: patch.country } : {}),
          ...(patch.sort !== undefined ? { sort: patch.sort } : {}),
          ...(patch.query !== undefined ? { query: patch.query } : {}),
          ...(patch.abnormal !== undefined ? { abnormal: patch.abnormal } : {}),
          ...(patch.view !== undefined ? { view: patch.view } : {}),
        }));
        return;
      }
      setSearchParams(
        (current) => {
          const next = new URLSearchParams(current);
          if (patch.group !== undefined) {
            if (patch.group) next.set('group', patch.group);
            else next.delete('group');
          }
          if (patch.country !== undefined) {
            if (patch.country !== null) next.set('country', patch.country);
            else next.delete('country');
          }
          if (patch.sort !== undefined) {
            if (patch.sort && patch.sort !== 'default') next.set('sort', patch.sort);
            else next.delete('sort');
          }
          if (patch.query !== undefined) {
            const trimmed = patch.query.trim();
            if (trimmed) next.set('q', patch.query);
            else next.delete('q');
          }
          if (patch.abnormal !== undefined) {
            if (patch.abnormal) next.set('abnormal', '1');
            else next.delete('abnormal');
          }
          if (patch.view !== undefined) {
            if (patch.view === 'table') next.set('view', 'table');
            else next.delete('view');
          }
          return next;
        },
        { replace: true },
      );
    },
    [preview, setSearchParams],
  );

  useEffect(() => {
    if (preview) return;
    if (queryInput === urlQuery) return;
    const timer = window.setTimeout(() => {
      updateUrlParams({ query: queryInput });
    }, 200);
    return () => window.clearTimeout(timer);
  }, [preview, queryInput, urlQuery, updateUrlParams]);

  const currentSearch = preview ? '' : searchParams.toString();
  useEffect(() => {
    if (preview) return;
    try {
      if (currentSearch) sessionStorage.setItem(PUBLIC_STATUS_SEARCH_KEY, currentSearch);
      else sessionStorage.removeItem(PUBLIC_STATUS_SEARCH_KEY);
    } catch {
      // 忽略私有浏览禁用 sessionStorage 异常。
    }
  }, [preview, currentSearch]);

  const abnormalCount = useMemo(
    () => page.nodes.filter((n) => isAbnormalStatusNode(n, now)).length,
    [page.nodes, now],
  );

  const effectiveQuery = preview ? queryInput.trim().toLowerCase() : urlQuery.trim().toLowerCase();

  const { countries, nodes } = useMemo(() => {
    const grouped = page.nodes.filter((n) => group === null || n.group === group);
    const nextCountries = new Map<string, number>();
    for (const n of grouped) nextCountries.set(n.country, (nextCountries.get(n.country) ?? 0) + 1);
    const nextNodes = grouped.filter((n) => {
      if (country !== null && n.country !== country) return false;
      if (abnormalOnly && !isAbnormalStatusNode(n, now)) return false;
      if (effectiveQuery) {
        const hay =
          `${n.alias} ${n.group} ${n.country} ${n.subdivision ?? ''} ${n.city ?? ''}`.toLowerCase();
        if (!hay.includes(effectiveQuery)) return false;
      }
      return true;
    });
    const bandwidth = (n: StatusNode) =>
      n.fast && Date.parse(n.fast.expires_at) > now && n.fast.rx != null && n.fast.tx != null
        ? n.fast.rx + n.fast.tx
        : -1;
    if (sort === 'default') nextNodes.sort((a, b) => Number(b.online) - Number(a.online));
    if (sort === 'name') nextNodes.sort((a, b) => a.alias.localeCompare(b.alias, 'zh-CN'));
    if (sort === 'bandwidth') nextNodes.sort((a, b) => bandwidth(b) - bandwidth(a));
    if (sort === 'expiry')
      nextNodes.sort(
        (a, b) =>
          (a.expires ? Date.parse(a.expires) : Infinity) -
          (b.expires ? Date.parse(b.expires) : Infinity),
      );
    return { countries: nextCountries, nodes: nextNodes };
  }, [page.nodes, group, country, abnormalOnly, effectiveQuery, sort, now]);

  const groups = useMemo(
    () => Array.from(new Set(page.nodes.map((n) => n.group).filter(Boolean))),
    [page.nodes],
  );
  const showGroups = groups.length > 0 || group !== null;

  const hasFilters = Boolean(
    group !== null || country !== null || abnormalOnly || queryInput.trim(),
  );

  const groupControls = showGroups && (
    <div
      aria-label="公开分组"
      role="group"
      className="flex min-w-0 max-w-full flex-wrap items-center gap-1 rounded-(--radius-control) border border-border bg-surface p-1 sm:w-fit"
    >
      {[null, ...groups].map((g) => (
        <Button
          key={g ?? ''}
          size="sm"
          aria-pressed={g === group}
          className="shrink-0 max-sm:min-h-11 sm:min-w-18"
          title={g ?? '全部'}
          variant={g === group ? 'secondary' : 'ghost'}
          onClick={() => updateUrlParams({ group: g, country: null })}
        >
          <span className="block max-w-36 truncate max-sm:max-w-[min(13rem,60vw)]">
            {g ?? '全部'}
          </span>
        </Button>
      ))}
    </div>
  );
  const countryControls = countries.size > 0 && (
    <div
      aria-label="地区筛选"
      role="group"
      className="flex flex-wrap items-center gap-1 rounded-(--radius-control) border border-border bg-surface p-1 sm:gap-1.5 sm:px-2 sm:py-1.5"
    >
      {[...countries].map(([code, count]) => (
        <Button
          key={code}
          size="sm"
          className="shrink-0 max-sm:min-h-11"
          variant={country === code ? 'secondary' : 'ghost'}
          aria-pressed={country === code}
          onClick={() => updateUrlParams({ country: country === code ? null : code })}
        >
          <CountryFlag code={code} />
          <span>{code || '未知地区'}</span>
          <small className="rounded-(--radius-control) bg-surface-raised px-1.5 text-(length:--text-xs) tabular-nums">
            {count}
          </small>
        </Button>
      ))}
    </div>
  );

  if (page.nodes.length === 0) {
    return (
      <section className="v-card">
        <EmptyStates
          variant="empty"
          headingLevel={preview ? 3 : 2}
          compact={preview}
          title="暂无公开节点"
          description="当前还没有公开展示的节点，节点发布后将在此实时显示。"
        />
      </section>
    );
  }
  return (
    <div className="space-y-3 sm:space-y-4">
      <Summary
        showBilling={page.show_billing !== false}
        nodes={nodes}
        now={now}
        rates={page.rates}
      />
      <div className="space-y-2 sm:space-y-3">
        <div
          className={`flex flex-col gap-2 sm:gap-2.5 ${
            showGroups ? 'xl:flex-row xl:items-center xl:justify-between' : ''
          }`}
        >
          {!mobile && groupControls}

          <div
            className={`flex flex-col gap-2 sm:flex-row sm:flex-wrap sm:items-center ${
              showGroups ? 'sm:justify-between xl:justify-end' : 'sm:justify-between'
            }`}
          >
            <div className="flex min-w-0 items-center gap-2 sm:flex-initial">
              <div className="min-w-0 flex-1 sm:w-56 sm:flex-none">
                <FilterSearch
                  label="搜索公开节点"
                  hideLabel
                  placeholder="搜索节点别名或地区"
                  compactPlaceholder="节点别名或地区"
                  value={queryInput}
                  onValueChange={(val) => {
                    setQueryInput(val);
                    if (preview || val === '') updateUrlParams({ query: val });
                  }}
                />
              </div>
              <Button
                type="button"
                variant="secondary"
                aria-pressed={abnormalOnly}
                aria-label={`仅看离线/异常${abnormalCount > 0 ? ` (${abnormalCount})` : ''}`}
                className={`shrink-0 px-3! sm:px-3.5! ${
                  abnormalOnly
                    ? 'border-warning! bg-(--warning-muted)! text-(--status-warning-text)!'
                    : ''
                }`}
                onClick={() => updateUrlParams({ abnormal: !abnormalOnly })}
              >
                <AlertTriangle
                  size={15}
                  strokeWidth={1.75}
                  className={
                    abnormalCount > 0 || abnormalOnly
                      ? 'text-(--status-warning-text)'
                      : 'text-text-secondary'
                  }
                  aria-hidden="true"
                />
                <span className="sm:hidden">异常</span>
                <span className="hidden sm:inline">仅看离线/异常</span>
                {abnormalCount > 0 && <span className="tabular-nums">({abnormalCount})</span>}
              </Button>
            </div>

            <div className="flex min-w-0 items-center justify-between gap-2 sm:shrink-0">
              <MobileFilters
                title="筛选与排序节点"
                count={
                  [group !== null, country !== null, sort !== 'default'].filter(Boolean).length
                }
                onReset={() => updateUrlParams({ group: null, country: null, sort: 'default' })}
              >
                {(inDrawer) => (
                  <>
                    <div className="min-w-0 flex-1 sm:w-40 sm:flex-none">
                      <Select
                        label="排序"
                        hideLabel={!inDrawer}
                        value={sort}
                        onValueChange={(next) => updateUrlParams({ sort: next })}
                        options={[
                          { value: 'default', label: '默认顺序' },
                          { value: 'name', label: '按名称' },
                          { value: 'bandwidth', label: '带宽从高到低' },
                          { value: 'expiry', label: '到期从近到远' },
                        ]}
                      />
                    </div>
                    {inDrawer && groupControls && (
                      <div className="grid gap-2">
                        <h3 className="text-(length:--text-sm) font-medium">公开分组</h3>
                        {groupControls}
                      </div>
                    )}
                    {inDrawer && countryControls && (
                      <div className="grid gap-2">
                        <h3 className="text-(length:--text-sm) font-medium">地区</h3>
                        {countryControls}
                      </div>
                    )}
                  </>
                )}
              </MobileFilters>
              <SegmentedControl
                className="shrink-0"
                label="公开状态视图"
                value={view}
                onValueChange={(next) =>
                  updateUrlParams({ view: next === 'table' ? 'table' : 'cards' })
                }
                options={[
                  { value: 'cards', label: '卡片' },
                  { value: 'table', label: '紧凑表格' },
                ]}
              />
            </div>
          </div>
        </div>
        {!mobile && countryControls}
      </div>
      {nodes.length ? (
        view === 'table' ? (
          <PublicStatusTable
            nodes={nodes}
            showBilling={page.show_billing !== false}
            now={now}
            link={!preview}
            backSearch={currentSearch}
          />
        ) : (
          <div className="grid gap-2 sm:grid-cols-1 md:grid-cols-2 lg:grid-cols-3 2xl:grid-cols-4">
            {nodes.map((n) => (
              <NodeCard
                showBilling={page.show_billing !== false}
                key={n.id}
                node={n}
                now={now}
                snapshotAt={page.at}
                link={!preview}
                backSearch={currentSearch}
              />
            ))}
          </div>
        )
      ) : (
        <section className="v-card">
          <EmptyStates
            variant="no-results"
            headingLevel={preview ? 3 : 2}
            compact={preview}
            title="当前筛选范围内没有公开节点"
            description="切换分组或地区，或重置筛选以查看全部公开节点。"
            action={
              hasFilters && (
                <Button
                  variant="secondary"
                  onClick={() => {
                    setQueryInput('');
                    updateUrlParams({ group: null, country: null, query: '', abnormal: false });
                  }}
                >
                  重置筛选
                </Button>
              )
            }
          />
        </section>
      )}
    </div>
  );
}
