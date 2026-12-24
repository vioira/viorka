import { AlertTriangle, Info } from 'lucide-react';
import { type ReactNode, useCallback, useEffect, useLayoutEffect, useMemo, useState } from 'react';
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
import { formatIPRegion, formatRegionCode } from '@/utils/ip-region';
import { bytes, formatCNY, rentalValue, speed, statusFullFresh } from '../format';
import { useOverviewCache } from '../overview-cache';
import { TrafficSource } from './NodeCard';
import {
  bandwidthRates,
  bandwidthValue,
  countryBar,
  filterToolbar,
  overviewLayout,
  summaryActionButton,
  summaryCard,
  summaryGrid,
  summaryValue,
} from './overview-layout';
import { ActiveTagFilter, PublicTagFilter } from './PublicNodeTags';
import PublicStatusTable from './PublicStatusTable';
import RenewalReminder from './RenewalReminder';
import StatusCardGrid from './StatusCardGrid';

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

const assetTiers = [
  { min: 10000, label: '富佬' },
  { min: 1000, label: '顶级' },
  { min: 100, label: '标准' },
  { min: 0, label: '入门' },
];
const assetTierGuide = assetTiers.slice().reverse();

function AssetStat({
  nodes,
  rates,
  now,
}: {
  nodes: StatusNode[];
  rates: StatusPage['rates'];
  now: number;
}) {
  const dates = new Set<string>();
  const { value, count } = total(nodes, (node) => {
    const remaining = rentalValue(node, rates, now);
    if (remaining && node.currency !== 'CNY') {
      for (const currency of ['CNY', node.currency]) {
        const date = rates.quotes?.[currency]?.date;
        if (date) dates.add(date);
      }
    }
    return remaining;
  });
  const amount = Math.round(value * 100) / 100;
  const tier = assetTiers.find(({ min }) => count > 0 && amount >= min);
  const status = count < nodes.length ? (count ? '部分节点估值' : '暂无法估值') : '';
  const rateDates = [...dates].sort().join('、');
  return (
    <Stat
      label="资产概览"
      action={<RenewalReminder nodes={nodes} now={now} />}
      formatted={formatCNY(amount)}
      known={count > 0}
      context={
        rateDates ? (
          <>
            {status && `${status}，`}汇率
            <span className="sr-only @min-[10rem]:not-sr-only">日期</span> {rateDates}
          </>
        ) : (
          status || '剩余租期估值'
        )
      }
      grade={tier?.label ?? ''}
    />
  );
}

function Summary({
  showBilling,
  nodes,
  rates,
  now,
}: {
  showBilling: boolean | 'pending';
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
  const online = nodes.filter((n) => n.online).length;
  const amount = inbound + outbound;
  return (
    <section aria-label="当前筛选范围汇总" className="space-y-3">
      <div className={summaryGrid(Boolean(showBilling))}>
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
        <BandwidthStat
          tx={tx}
          rx={rx}
          fresh={fresh.length}
          count={nodes.length}
          showBilling={showBilling === true}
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
        {showBilling === 'pending' ? (
          <Stat label="资产概览" formatted="" known={false} context="等待同步" grade="" />
        ) : (
          showBilling && <AssetStat nodes={nodes} rates={rates} now={now} />
        )}
      </div>
    </section>
  );
}

function BandwidthStat({
  tx,
  rx,
  fresh,
  count,
  showBilling,
}: {
  tx: number;
  rx: number;
  fresh: number;
  count: number;
  showBilling: boolean;
}) {
  const [value, unit] = speed(fresh ? tx + rx : null).split(' ');
  const directions = [
    { label: '上行', arrow: '↑', rate: tx },
    { label: '下行', arrow: '↓', rate: rx },
  ];
  const grade = !count ? (
    '暂无读数'
  ) : fresh < count ? (
    <>
      <span className="sr-only @min-[11.5rem]:not-sr-only">有读数 </span>
      {fresh}/{count}
    </>
  ) : tx + rx === 0 ? (
    '空闲'
  ) : tx + rx < MB ? (
    '轻载'
  ) : (
    '活跃'
  );

  return (
    <article className={`${summaryCard} @container`}>
      <div className="grid flex-1 grid-cols-[minmax(0,1fr)_auto_auto] content-between items-center gap-x-1 gap-y-2 text-(length:--text-xs) text-text-secondary">
        <span className="whitespace-nowrap font-medium">
          <span className="sr-only @min-[8.5rem]:not-sr-only">实时</span>带宽
        </span>
        <div className="col-start-3 row-start-1 flex h-[1lh] items-center">
          <Popover>
            <PopoverTrigger asChild>
              <Button variant="ghost" aria-label="分级依据" className={summaryActionButton}>
                <Info size={14} strokeWidth={1.75} aria-hidden />
              </Button>
            </PopoverTrigger>
            <PopoverContent
              align="end"
              aria-label="汇总分级"
              className="space-y-2 text-(length:--text-sm) tabular-nums"
            >
              <h2 className="font-medium">汇总分级</h2>
              <p>实时带宽为上下行之和。0 B/s 为空闲，低于 1 MB/s 为轻载，达到 1 MB/s 为活跃。</p>
              {fresh < count && (
                <p>
                  当前 {count} 台节点中有 {fresh} 台提供有效带宽读数。
                </p>
              )}
              <p>累计流量以 100 GB 和 1 TB 为中度、重度起点。</p>
              {showBilling && (
                <>
                  <p>剩余租期按人民币估值，未配置价格按免费计算。</p>
                  <dl className="grid grid-cols-2 gap-x-4 gap-y-1 text-(length:--text-xs)">
                    {assetTierGuide.map(({ min, label }) => (
                      <div key={min} className="flex justify-between gap-1">
                        <dt className="font-medium">{label}</dt>
                        <dd className="text-text-secondary">¥{min.toLocaleString('zh-CN')} 起</dd>
                      </div>
                    ))}
                  </dl>
                </>
              )}
            </PopoverContent>
          </Popover>
        </div>
        <strong
          className={`col-span-full row-start-2 ${bandwidthValue} ${fresh ? 'text-(--status-warning-text)' : 'text-foreground'}`}
        >
          {value}
          {unit && (
            <small className="text-(length:--text-xs) font-medium text-text-secondary @min-[9rem]:text-(length:--text-sm)">
              {' '}
              {unit}
            </small>
          )}
        </strong>
        <div className={`col-span-full row-start-3 @min-[18rem]:col-span-1 ${bandwidthRates}`}>
          {directions.map(({ label, arrow, rate }) => (
            <span
              key={label}
              className="flex items-baseline justify-between gap-1 whitespace-nowrap @min-[11.5rem]:justify-start"
            >
              <span aria-hidden className="hidden @min-[11.5rem]:inline">
                {arrow}
              </span>
              <span className="@min-[11.5rem]:sr-only">{label}</span>
              {speed(fresh ? rate : null)}
            </span>
          ))}
        </div>
        <strong className="col-start-2 row-start-1 mr-1 justify-self-end whitespace-nowrap font-medium text-(--accent-strong) @min-[18rem]:col-end-4 @min-[18rem]:row-start-3 @min-[18rem]:mr-0">
          {grade}
        </strong>
      </div>
    </article>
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
    <article className={`${summaryCard} @container`}>
      <div className="flex items-center justify-between gap-1 text-(length:--text-xs) font-medium text-text-secondary">
        <span>{label}</span>
        {action && <span className="flex h-[1lh] items-center">{action}</span>}
      </div>
      <strong className={`wrap-anywhere font-medium ${summaryValue}`}>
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
        <strong className="ml-auto font-medium text-(--accent-strong)">{grade}</strong>
      </div>
    </article>
  );
}
export default function StatusOverview({
  page,
  now,
  preview = false,
  cached = false,
  connected = page.live && !cached && !preview,
  loading = false,
}: {
  page: StatusPage;
  now: number;
  preview?: boolean;
  cached?: boolean;
  connected?: boolean;
  loading?: boolean;
}) {
  const showBilling = page.show_billing !== false && (cached ? 'pending' : true);
  const cache = useOverviewCache();
  const expiryOrder = cached ? cache?.expiryOrder : undefined;
  const mobile = useMobileViewport();
  const [searchParams, setSearchParams] = useSearchParams();
  const [localState, setLocalState] = useState<{
    group: string | null;
    tag: string | null;
    country: string | null;
    sort: string;
    query: string;
    abnormal: boolean;
    view: 'cards' | 'table';
  }>({
    group: null,
    tag: null,
    country: null,
    sort: 'default',
    query: '',
    abnormal: false,
    view: 'cards',
  });

  const group = preview ? localState.group : searchParams.get('group') || null;
  const tag = preview ? localState.tag : searchParams.get('tag') || null;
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
    (patch: Partial<typeof localState>) => {
      if (preview) {
        setLocalState((prev) => ({ ...prev, ...patch }));
        return;
      }
      setSearchParams(
        (current) => {
          const next = new URLSearchParams(current);
          if (patch.group !== undefined) {
            if (patch.group) next.set('group', patch.group);
            else next.delete('group');
          }
          if (patch.tag !== undefined) {
            if (patch.tag) next.set('tag', patch.tag);
            else next.delete('tag');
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

  const tagFilter = useMemo(
    () => ({
      selected: tag,
      toggle: (label: string) => updateUrlParams({ tag: label === tag ? null : label }),
    }),
    [tag, updateUrlParams],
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

  const taggedNodes = useMemo(
    () => (tag === null ? page.nodes : page.nodes.filter((n) => n.tags.includes(tag))),
    [page.nodes, tag],
  );
  const abnormalCount = useMemo(
    () => taggedNodes.filter((n) => isAbnormalStatusNode(n, now)).length,
    [taggedNodes, now],
  );

  const effectiveQuery = preview ? queryInput.trim().toLowerCase() : urlQuery.trim().toLowerCase();

  const { countries, nodes } = useMemo(() => {
    const grouped = taggedNodes.filter((n) => group === null || n.group === group);
    const nextCountries = new Map<string, number>();
    for (const n of grouped) nextCountries.set(n.country, (nextCountries.get(n.country) ?? 0) + 1);
    const nextNodes = grouped.filter((n) => {
      if (country !== null && n.country !== country) return false;
      if (abnormalOnly && !isAbnormalStatusNode(n, now)) return false;
      if (effectiveQuery) {
        const fields = [
          n.alias,
          n.group,
          ...n.tags,
          formatRegionCode(n.country),
          formatIPRegion(n.country),
          n.subdivision,
          n.city,
        ];
        if (!fields.join(' ').toLowerCase().includes(effectiveQuery)) return false;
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
    if (sort === 'expiry' && expiryOrder)
      nextNodes.sort(
        (a, b) => (expiryOrder.get(a.id) ?? Infinity) - (expiryOrder.get(b.id) ?? Infinity),
      );
    else if (sort === 'expiry')
      nextNodes.sort(
        (a, b) =>
          (a.expires ? Date.parse(a.expires) : Infinity) -
          (b.expires ? Date.parse(b.expires) : Infinity),
      );
    return { countries: nextCountries, nodes: nextNodes };
  }, [taggedNodes, group, country, abnormalOnly, effectiveQuery, sort, now, expiryOrder]);

  useLayoutEffect(() => {
    if (preview || !cache || cached) return;
    cache.expiryOrder =
      sort === 'expiry' ? new Map(nodes.map((node, index) => [node.id, index])) : undefined;
  }, [preview, cache, cached, sort, nodes]);

  const groups = useMemo(
    () => Array.from(new Set(page.nodes.map((n) => n.group).filter(Boolean))),
    [page.nodes],
  );
  const showGroups = groups.length > 0 || group !== null;

  const hasFilters = Boolean(
    group !== null || tag !== null || country !== null || abnormalOnly || queryInput.trim(),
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
  const table = view === 'table' && nodes.length > 0;
  const inlineCountries = table && !mobile;
  const activeTag = tag && (
    <ActiveTagFilter label={tag} onClear={() => updateUrlParams({ tag: null })} />
  );
  const countryControls = (countries.size > 0 || (!mobile && activeTag)) && (
    <div className={inlineCountries ? 'flex flex-wrap items-center gap-1' : countryBar}>
      {!mobile && activeTag}
      <div role="group" aria-label="地区筛选" className="contents">
        {[...countries].map(([code, count]) => (
          <Button
            key={code}
            size="sm"
            className={
              inlineCountries
                ? 'shrink-0 px-2! aria-pressed:border-accent! aria-pressed:bg-(--table-row-selected)!'
                : 'shrink-0 max-sm:min-h-11'
            }
            variant={country === code ? 'secondary' : 'ghost'}
            title={formatIPRegion(code)}
            aria-pressed={country === code}
            onClick={() => updateUrlParams({ country: country === code ? null : code })}
          >
            <CountryFlag code={code} />
            <span>{formatRegionCode(code) || '未知地区'}</span>
            <small
              className={`text-(length:--text-xs) tabular-nums ${inlineCountries ? 'text-text-secondary' : 'rounded-(--radius-control) bg-surface-raised px-1.5'}`}
            >
              {count}
            </small>
          </Button>
        ))}
      </div>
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
    <div className={overviewLayout}>
      <Summary showBilling={showBilling} nodes={nodes} now={now} rates={page.rates} />
      <div className="space-y-2 sm:space-y-3">
        <div
          className={`flex flex-col gap-2 sm:gap-2.5 ${
            showGroups ? 'xl:flex-row xl:items-center xl:justify-between' : ''
          }`}
        >
          {!mobile && groupControls}

          <div className={`${filterToolbar} ${showGroups ? 'xl:justify-end' : ''}`}>
            <div className="flex min-w-0 items-center gap-2 sm:flex-initial">
              <div className="min-w-0 flex-1 sm:w-52 sm:flex-none lg:w-56">
                <FilterSearch
                  label="搜索公开节点"
                  hideLabel
                  placeholder="节点/地区/标签"
                  compactPlaceholder="搜索节点"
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
                  [group !== null, tag !== null, country !== null, sort !== 'default'].filter(
                    Boolean,
                  ).length
                }
                onReset={() =>
                  updateUrlParams({ group: null, tag: null, country: null, sort: 'default' })
                }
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
                    {inDrawer && activeTag && (
                      <div className="flex flex-wrap items-center gap-2">
                        <h3 className="text-(length:--text-sm) font-medium">标签</h3>
                        {activeTag}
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
        {!mobile && !table && countryControls}
        {mobile && activeTag}
      </div>
      {nodes.length ? (
        table ? (
          <PublicStatusTable
            nodes={nodes}
            showBilling={showBilling}
            now={now}
            link={!preview}
            loading={loading}
            toolbarStart={!mobile && countryControls}
          />
        ) : (
          <TrafficSource value={connected ? '实时' : '快照'}>
            <PublicTagFilter value={tagFilter}>
              <StatusCardGrid
                nodes={nodes}
                showBilling={showBilling}
                now={now}
                snapshotAt={page.at}
                preview={preview}
                cached={cached}
                syncing={cached && loading}
              />
            </PublicTagFilter>
          </TrafficSource>
        )
      ) : (
        <section className="v-card">
          <EmptyStates
            variant="no-results"
            headingLevel={preview ? 3 : 2}
            compact={preview}
            title="当前筛选范围内没有公开节点"
            description="调整筛选条件，或重置筛选以查看全部公开节点。"
            action={
              hasFilters && (
                <Button
                  variant="secondary"
                  onClick={() => {
                    setQueryInput('');
                    updateUrlParams({
                      group: null,
                      tag: null,
                      country: null,
                      query: '',
                      abnormal: false,
                    });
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
