import { ArrowRight, ChevronRight, Globe } from 'lucide-react';
import { type Ref, useImperativeHandle, useMemo, useRef, useState } from 'react';
import {
  getPortalGrantLink,
  type MemberPortal,
  type MemberPortalService,
  type MemberRelaySummary,
} from '@/api/members';
import { subscriptionFormats } from '@/api/subscriptions';
import { Badge, type BadgeTone } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { CopyButton } from '@/components/arc/copy-button/copy-button';
import { Drawer, DrawerContent, useDrawerItem } from '@/components/arc/drawer/drawer';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import { CountryFlag } from '@/components/country-flag';
import EmptyStates from '@/components/empty-states';
import GrantConnectionActions from '@/components/engine-connections/GrantConnectionActions';
import { FilterSearch } from '@/components/mobile-filters';
import { endpointText } from '@/components/proxy/relay-meta';
import { formatBytes } from '@/utils/byte-units';
import { formatIPRegion } from '@/utils/ip-region';
import type { PortalFormatKey } from '@/utils/subscription-import';
import {
  grantStatusBadge,
  unavailableReasonLabel,
} from '@/views/subscriptions/components/service-meta';
import { formatPortalTime, protocolLabel } from '../portal-utils';

export interface ServiceDirectoryHandle {
  showAttentionServices: () => void;
}

export interface ServiceDirectoryCardProps {
  data: MemberPortal;
  token?: string;
  selectedFormat: PortalFormatKey;
  ref?: Ref<ServiceDirectoryHandle>;
}

type DirectoryEntry =
  | { kind: 'direct'; key: string; service: MemberPortalService }
  | { kind: 'relay'; key: string; relay: MemberRelaySummary };

function entryStatusMeta(entry: DirectoryEntry): {
  available: boolean;
  label: string;
  tone: BadgeTone;
  reasonText: string;
} {
  if (entry.kind === 'direct') {
    const { service } = entry;
    const { label, tone } = grantStatusBadge(service.status, service.reason, '可用', '待生效');
    return {
      available: service.status === 'available',
      label,
      tone,
      reasonText:
        service.status === 'available'
          ? '已生效，可正常连接与导出'
          : unavailableReasonLabel(service.reason ?? ''),
    };
  }
  const { relay } = entry;
  const available = relay.status === 'available';
  const tone: BadgeTone = available ? 'success' : relay.status === 'pending' ? 'warning' : 'danger';
  const label = available
    ? relay.connection_engine_id
      ? '可用'
      : '已发布'
    : relay.status === 'pending'
      ? '待生效'
      : '已暂停';
  return {
    available,
    label,
    tone,
    reasonText: available ? '独享中转入口已就绪' : unavailableReasonLabel(relay.reason ?? ''),
  };
}

function canExportEntry(data: MemberPortal, token: string | undefined, entry: DirectoryEntry) {
  if (!token || !data.subscription || data.subscription.revoked) return false;
  if (data.subscription_quota.status !== 'active') return false;
  if (entry.kind === 'direct') {
    return entry.service.status === 'available';
  }
  return Boolean(entry.relay.connection_engine_id) && data.relay_quota.status === 'active';
}

export default function ServiceDirectoryCard({
  data,
  token,
  selectedFormat,
  ref,
}: ServiceDirectoryCardProps) {
  const [typeTab, setTypeTab] = useState<'all' | 'direct' | 'relay'>('all');
  const [onlyAttention, setOnlyAttention] = useState(false);
  const [countryFilter, setCountryFilter] = useState<string>('all');
  const [query, setQuery] = useState('');
  const [inspectedKey, setInspectedKey] = useState<string | null>(null);
  const linkRequest = useRef<AbortController | null>(null);

  const heading = useRef<HTMLHeadingElement>(null);
  useImperativeHandle(
    ref,
    () => ({
      showAttentionServices() {
        setQuery('');
        setCountryFilter('all');
        setTypeTab('all');
        setOnlyAttention(true);
        heading.current?.focus({ preventScroll: true });
        const reduceMotion = window.matchMedia('(prefers-reduced-motion: reduce)').matches;
        heading.current?.scrollIntoView({
          behavior: reduceMotion ? 'auto' : 'smooth',
          block: 'start',
        });
      },
    }),
    [],
  );

  const directServices = data.subscription?.services ?? [];
  const relayRoutes = data.relay_routes;
  const hasRelays = relayRoutes.length > 0;
  const activeTypeTab = hasRelays ? typeTab : 'all';

  const allEntries = useMemo<DirectoryEntry[]>(
    () => [
      ...directServices.map((service) => ({
        kind: 'direct' as const,
        key: `direct:${service.engine_id}:${service.id}`,
        service,
      })),
      ...relayRoutes.map((relay) => ({
        kind: 'relay' as const,
        key: `relay:${relay.id}`,
        relay,
      })),
    ],
    [directServices, relayRoutes],
  );

  const availableCount = allEntries.filter((e) => entryStatusMeta(e).available).length;
  const attentionCount = allEntries.length - availableCount;
  const showSearch = allEntries.length >= 3 || query.length > 0;

  const countryChips = useMemo(() => {
    const counts = new Map<string, number>();
    for (const entry of allEntries) {
      if (activeTypeTab !== 'all' && entry.kind !== activeTypeTab) continue;
      const rawCode =
        entry.kind === 'relay' ? entry.relay.node_country_code : entry.service.node_country_code;
      const code = rawCode?.trim().toUpperCase() ?? '';
      if (!/^[A-Z]{2}$/.test(code)) continue;
      counts.set(code, (counts.get(code) ?? 0) + 1);
    }
    return [...counts.entries()]
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([code, count]) => ({
        code,
        count,
        label: formatIPRegion(code),
      }));
  }, [activeTypeTab, allEntries]);

  const activeCountry =
    countryFilter !== 'all' && countryChips.some((chip) => chip.code === countryFilter)
      ? countryFilter
      : 'all';

  const selectedFormatLabel =
    selectedFormat === 'auto'
      ? '自动识别'
      : (subscriptionFormats.find((f) => f.value === selectedFormat)?.label ?? selectedFormat);

  const filteredEntries = useMemo(() => {
    const q = query.trim().toLowerCase();
    return allEntries.filter((entry) => {
      if (activeTypeTab !== 'all' && entry.kind !== activeTypeTab) return false;
      const status = entryStatusMeta(entry);
      if (onlyAttention && status.available) return false;
      if (activeCountry !== 'all') {
        const entryCountry =
          (entry.kind === 'relay' ? entry.relay.node_country_code : entry.service.node_country_code)
            ?.trim()
            .toUpperCase() ?? '';
        if (entryCountry !== activeCountry) return false;
      }
      if (!q) return true;
      const haystack =
        entry.kind === 'direct'
          ? [
              entry.service.name,
              entry.service.id,
              entry.service.node_name,
              entry.service.protocol,
              protocolLabel(entry.service.protocol),
              entry.service.public_host,
            ]
          : [
              entry.relay.name,
              entry.relay.id,
              entry.relay.node_name,
              entry.relay.landing_name,
              entry.relay.landing_node_name,
              entry.relay.protocol,
              protocolLabel(entry.relay.protocol),
              entry.relay.public_host,
            ];
      return haystack.filter(Boolean).join(' ').toLowerCase().includes(q);
    });
  }, [activeCountry, activeTypeTab, allEntries, onlyAttention, query]);

  const currentInspected = useMemo(
    () => allEntries.find((entry) => entry.key === inspectedKey) ?? null,
    [allEntries, inspectedKey],
  );
  const drawerEntry = useDrawerItem(currentInspected);

  const enabledFormats = subscriptionFormats.filter((fmt) =>
    Boolean(data.subscription?.format_urls?.[fmt.value]),
  );
  const compatFormats = enabledFormats.length > 0 ? enabledFormats : subscriptionFormats;

  function renderExportActions(entry: DirectoryEntry, compact = false) {
    if (!token || !canExportEntry(data, token, entry)) return null;
    if (entry.kind === 'direct') {
      const { service } = entry;
      return (
        <GrantConnectionActions
          key={`${service.engine_id}:${service.id}:${service.grant_version ?? 0}`}
          name={service.name || service.id}
          disabled={compact && !!currentInspected}
          requestRef={linkRequest}
          qrLabel={compact ? '二维码' : '查看二维码'}
          qrVariant="secondary"
          loadLink={(signal) => getPortalGrantLink(token, service.engine_id, service.id, signal)}
        />
      );
    }
    const { relay } = entry;
    const engineId = relay.connection_engine_id;
    if (!engineId) return null;
    return (
      <GrantConnectionActions
        key={`${engineId}:${relay.id}`}
        name={relay.name || relay.id}
        disabled={compact && !!currentInspected}
        requestRef={linkRequest}
        qrLabel={compact ? '二维码' : '查看二维码'}
        qrVariant="secondary"
        loadLink={(signal) => getPortalGrantLink(token, engineId, relay.id, signal)}
      />
    );
  }

  return (
    <section className="v-card space-y-4" aria-labelledby="member-services-title">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-3">
          <h2
            id="member-services-title"
            ref={heading}
            tabIndex={-1}
            className="v-card-title scroll-mt-4"
          >
            服务节点
          </h2>
          {hasRelays ? (
            <SegmentedControl
              label="服务类型切换"
              value={activeTypeTab}
              onValueChange={(next) =>
                setTypeTab(next === 'direct' || next === 'relay' ? next : 'all')
              }
              options={[
                {
                  value: 'all',
                  label: '全部',
                  accessory: <span className="tabular-nums">{allEntries.length}</span>,
                },
                {
                  value: 'direct',
                  label: '直连',
                  accessory: <span className="tabular-nums">{directServices.length}</span>,
                },
                {
                  value: 'relay',
                  label: '独享中转',
                  accessory: <span className="tabular-nums">{relayRoutes.length}</span>,
                },
              ]}
            />
          ) : (
            <Badge size="sm" tone="neutral" className="tabular-nums">
              {availableCount} / {allEntries.length} 可用
            </Badge>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {attentionCount > 0 && (
            <Button
              type="button"
              size="sm"
              variant="secondary"
              aria-pressed={onlyAttention}
              onClick={() => setOnlyAttention((v) => !v)}
              className={
                onlyAttention
                  ? 'border-warning bg-(--warning-muted) text-(--status-warning-text)'
                  : undefined
              }
            >
              仅看异常 ({attentionCount})
            </Button>
          )}
          {showSearch && (
            <div className="w-full sm:w-52">
              <FilterSearch
                compactPlaceholder="节点、地区或协议"
                label="搜索服务节点"
                hideLabel
                value={query}
                onValueChange={setQuery}
                placeholder="搜索节点、地区或协议"
              />
            </div>
          )}
        </div>
      </div>

      {countryChips.length > 1 && (
        <div className="flex flex-wrap gap-1.5" role="group" aria-label="按地区筛选节点">
          <button
            type="button"
            aria-pressed={activeCountry === 'all'}
            onClick={() => setCountryFilter('all')}
            className={`inline-flex items-center gap-1.5 rounded-(--radius-control) border-[1px] px-2.5 py-1 text-(length:--text-xs) transition-colors ${
              activeCountry === 'all'
                ? 'border-(--table-row-selected-border) bg-(--table-row-selected) font-medium text-foreground'
                : 'border-border bg-surface text-text-secondary hover:bg-(--table-row-hover) hover:text-foreground'
            }`}
          >
            全部地区
          </button>
          {countryChips.map((chip) => {
            const active = activeCountry === chip.code;
            return (
              <button
                key={chip.code}
                type="button"
                aria-pressed={active}
                onClick={() => setCountryFilter(active ? 'all' : chip.code)}
                className={`inline-flex items-center gap-1.5 rounded-(--radius-control) border-[1px] px-2.5 py-1 text-(length:--text-xs) tabular-nums transition-colors ${
                  active
                    ? 'border-(--table-row-selected-border) bg-(--table-row-selected) font-medium text-foreground'
                    : 'border-border bg-surface text-text-secondary hover:bg-(--table-row-hover) hover:text-foreground'
                }`}
              >
                <CountryFlag code={chip.code} />
                <span>{chip.label}</span>
                <span className="text-text-muted">{chip.count}</span>
              </button>
            );
          })}
        </div>
      )}

      {allEntries.length === 0 ? (
        <EmptyStates
          compact
          headingLevel={3}
          variant="empty"
          title="尚未关联代理服务"
          description="管理员为您分配直连服务或独享中转后，可用节点将在此处显示。"
        />
      ) : filteredEntries.length === 0 ? (
        <EmptyStates
          compact
          headingLevel={3}
          variant="no-results"
          title="没有匹配的服务节点"
          description="尝试清空搜索关键词或重置筛选条件。"
          action={
            <Button
              type="button"
              size="sm"
              variant="secondary"
              onClick={() => {
                setQuery('');
                setOnlyAttention(false);
                setCountryFilter('all');
                setTypeTab('all');
              }}
            >
              重置筛选
            </Button>
          }
        />
      ) : (
        <>
          <ul className="divide-y divide-border-subtle overflow-hidden rounded-(--radius-control) border-[1px] border-border bg-surface">
            {filteredEntries.map((entry) => {
              const status = entryStatusMeta(entry);
              const isRelay = entry.kind === 'relay';
              const countryCode = isRelay
                ? entry.relay.node_country_code
                : entry.service.node_country_code;
              const name = isRelay
                ? entry.relay.name || entry.relay.id
                : entry.service.name || entry.service.id;
              const proto = protocolLabel(isRelay ? entry.relay.protocol : entry.service.protocol);
              const incompatibleList = isRelay
                ? entry.relay.incompatible_formats
                : entry.service.incompatible_formats;
              const incompatible =
                selectedFormat !== 'auto' && Boolean(incompatibleList?.includes(selectedFormat));

              const landingLabel = isRelay
                ? entry.relay.landing_name || entry.relay.landing_node_name
                : '';

              return (
                <li
                  key={entry.key}
                  className="flex flex-wrap items-center justify-between gap-3 px-4 py-3.5 transition-colors hover:bg-(--table-row-hover)"
                >
                  <button
                    type="button"
                    onClick={() => setInspectedKey(entry.key)}
                    className="flex min-w-0 flex-1 basis-full items-start gap-3 text-left sm:min-w-[220px] sm:basis-0"
                  >
                    <span className="mt-0.5 inline-flex h-5 w-5 shrink-0 items-center justify-center">
                      {countryCode ? (
                        <CountryFlag code={countryCode} />
                      ) : (
                        <Globe
                          size={15}
                          strokeWidth={1.75}
                          className="text-text-muted"
                          aria-hidden="true"
                        />
                      )}
                    </span>

                    <div className="min-w-0 flex-1 space-y-1">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="break-all text-(length:--text-sm) font-medium text-foreground">
                          {name}
                        </span>
                        {isRelay && (
                          <Badge size="sm" tone="info">
                            独享中转
                          </Badge>
                        )}
                        {proto && (
                          <Badge size="sm" tone="neutral">
                            {proto}
                          </Badge>
                        )}
                        <Badge size="sm" role="status" tone={status.tone}>
                          {status.label}
                        </Badge>
                        {incompatible && (
                          <Badge size="sm" tone="warning">
                            {selectedFormatLabel} 不支持
                          </Badge>
                        )}
                      </div>

                      <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-(length:--text-xs) tabular-nums text-text-secondary">
                        {isRelay ? (
                          <>
                            <span className="inline-flex items-center gap-1">
                              <span>{entry.relay.node_name || '中转入口'}</span>
                              {landingLabel && (
                                <>
                                  <ArrowRight size={12} strokeWidth={1.75} aria-hidden="true" />
                                  {entry.relay.landing_country_code && (
                                    <CountryFlag code={entry.relay.landing_country_code} />
                                  )}
                                  <span>{landingLabel}</span>
                                </>
                              )}
                            </span>
                            {entry.relay.public_host && entry.relay.public_port ? (
                              <>
                                <span className="text-text-muted" aria-hidden="true">
                                  /
                                </span>
                                <span className="font-mono">
                                  {endpointText({
                                    host: entry.relay.public_host,
                                    port: entry.relay.public_port,
                                  })}
                                </span>
                              </>
                            ) : null}
                            {!status.available && (
                              <>
                                <span className="text-text-muted" aria-hidden="true">
                                  /
                                </span>
                                <span className="text-(--status-negative-text)">
                                  {status.reasonText}
                                </span>
                              </>
                            )}
                          </>
                        ) : (
                          <>
                            <span>节点 {entry.service.node_name}</span>
                            {status.available ? (
                              <>
                                <span className="text-text-muted" aria-hidden="true">
                                  /
                                </span>
                                <span>已用 {formatBytes(entry.service.used_bytes ?? 0)}</span>
                                {entry.service.meter_sampled_at && (
                                  <span className="hidden text-text-muted sm:inline">
                                    / 计量 {formatPortalTime(entry.service.meter_sampled_at)}
                                  </span>
                                )}
                              </>
                            ) : (
                              <>
                                <span className="text-text-muted" aria-hidden="true">
                                  /
                                </span>
                                <span
                                  className={
                                    entry.service.status === 'pending'
                                      ? 'text-(--status-warning-text)'
                                      : 'text-(--status-negative-text)'
                                  }
                                >
                                  {status.reasonText}
                                </span>
                              </>
                            )}
                          </>
                        )}
                      </div>
                    </div>
                  </button>

                  <div className="ml-auto flex flex-wrap items-center gap-1.5">
                    {renderExportActions(entry, true)}
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      aria-label={`查看 ${name} 详情`}
                      onClick={() => setInspectedKey(entry.key)}
                    >
                      <ChevronRight size={15} strokeWidth={1.75} aria-hidden="true" />
                    </Button>
                  </div>
                </li>
              );
            })}
          </ul>
          <p className="text-(length:--text-xs) text-text-muted">
            点击任意节点行可查看公网入口、协议内核与客户端兼容明细。
          </p>
        </>
      )}

      <Drawer
        open={Boolean(currentInspected)}
        onOpenChange={(open) => {
          if (!open) setInspectedKey(null);
        }}
      >
        {drawerEntry && (
          <ServiceInspectorContent
            data={data}
            entry={drawerEntry}
            compatFormats={compatFormats}
            exportActions={renderExportActions(drawerEntry, false)}
          />
        )}
      </Drawer>
    </section>
  );
}

function ServiceInspectorContent({
  data,
  entry,
  compatFormats,
  exportActions,
}: {
  data: MemberPortal;
  entry: DirectoryEntry;
  compatFormats: readonly { value: string; label: string }[];
  exportActions: React.ReactNode;
}) {
  const isRelay = entry.kind === 'relay';
  const status = entryStatusMeta(entry);
  const title = isRelay
    ? entry.relay.name || entry.relay.id
    : entry.service.name || entry.service.id;
  const proto = protocolLabel(isRelay ? entry.relay.protocol : entry.service.protocol);
  const subtitle = isRelay
    ? `${entry.relay.node_name || '独享中转入口'}${entry.relay.landing_name ? ` → ${entry.relay.landing_name}` : ''}`
    : `${entry.service.node_name}${proto ? ` / ${proto}` : ''}`;

  const publicHost = isRelay ? entry.relay.public_host : entry.service.public_host;
  const publicPort = isRelay ? entry.relay.public_port : entry.service.public_port;
  const endpoint =
    publicHost && publicPort ? endpointText({ host: publicHost, port: publicPort }) : '';

  const incompatibleSet = new Set<string>(
    (isRelay ? entry.relay.incompatible_formats : entry.service.incompatible_formats) ?? [],
  );
  const singBoxMin = isRelay
    ? entry.relay.sing_box_min_version
    : entry.service.sing_box_min_version;
  const sampledAt = isRelay ? entry.relay.meter_sampled_at : entry.service.meter_sampled_at;

  return (
    <DrawerContent
      className="z-50!"
      title={title}
      titleDetail={subtitle}
      footer={
        exportActions ? (
          <div className="flex flex-wrap items-center justify-end gap-2">{exportActions}</div>
        ) : (
          <p className="text-(length:--text-xs) text-text-muted">
            {data.subscription_quota.status !== 'active'
              ? '订阅额度不可用，当前无法导出连接链接。'
              : '当前状态暂不支持导出单节点连接链接。'}
          </p>
        )
      }
    >
      <div className="space-y-5">
        <div className="flex items-center justify-between gap-3 rounded-(--radius-control) border-[1px] border-border-subtle bg-background p-3.5">
          <div className="min-w-0 space-y-0.5">
            <p className="text-(length:--text-xs) text-text-muted">当前状态</p>
            <p className="text-(length:--text-sm) font-medium text-foreground">
              {status.reasonText}
            </p>
          </div>
          <Badge size="sm" tone={status.tone} className="shrink-0">
            {status.label}
          </Badge>
        </div>

        <div className="space-y-2">
          <h3 className="text-(length:--text-xs) font-medium text-text-muted">连接参数与计量</h3>
          <dl className="divide-y divide-border-subtle rounded-(--radius-control) border-[1px] border-border bg-background px-3.5">
            <div className="flex items-center justify-between gap-3 py-2.5 text-(length:--text-xs)">
              <dt className="text-text-secondary">接入类型</dt>
              <dd className="font-medium text-foreground">
                {isRelay ? '独享中转入口' : '直连代理服务'}
              </dd>
            </div>
            {proto && (
              <div className="flex items-center justify-between gap-3 py-2.5 text-(length:--text-xs)">
                <dt className="text-text-secondary">传输协议</dt>
                <dd className="font-medium text-foreground">
                  {proto}
                  {!isRelay && entry.service.engine ? ` (${entry.service.engine})` : ''}
                </dd>
              </div>
            )}
            <div className="flex items-center justify-between gap-3 py-2.5 text-(length:--text-xs)">
              <dt className="text-text-secondary">公网入口</dt>
              <dd className="flex min-w-0 items-center gap-1.5 font-mono tabular-nums text-foreground">
                <span className="truncate">{endpoint || '尚无可用入口'}</span>
                {endpoint && <CopyButton value={endpoint} label="复制" variant="plain" />}
              </dd>
            </div>
            {isRelay && (entry.relay.landing_name || entry.relay.landing_node_name) && (
              <div className="flex items-center justify-between gap-3 py-2.5 text-(length:--text-xs)">
                <dt className="text-text-secondary">落地服务</dt>
                <dd className="text-right font-medium text-foreground">
                  {entry.relay.landing_node_name && entry.relay.landing_name
                    ? `${entry.relay.landing_node_name} / ${entry.relay.landing_name}`
                    : entry.relay.landing_name || entry.relay.landing_node_name}
                </dd>
              </div>
            )}
            {!isRelay && (
              <div className="flex items-center justify-between gap-3 py-2.5 text-(length:--text-xs)">
                <dt className="text-text-secondary">已计入流量</dt>
                <dd className="font-medium tabular-nums text-foreground">
                  {formatBytes(entry.service.used_bytes ?? 0)}
                </dd>
              </div>
            )}
            {sampledAt && (
              <div className="flex items-center justify-between gap-3 py-2.5 text-(length:--text-xs)">
                <dt className="text-text-secondary">最近计量时间</dt>
                <dd className="tabular-nums text-foreground">{formatPortalTime(sampledAt)}</dd>
              </div>
            )}
            {singBoxMin && (
              <div className="flex items-center justify-between gap-3 py-2.5 text-(length:--text-xs)">
                <dt className="text-text-secondary">sing-box 最低版本</dt>
                <dd className="font-mono tabular-nums text-foreground">{singBoxMin}+</dd>
              </div>
            )}
          </dl>
        </div>

        <div className="space-y-2">
          <h3 className="text-(length:--text-xs) font-medium text-text-muted">客户端格式兼容性</h3>
          <ul className="divide-y divide-border-subtle rounded-(--radius-control) border-[1px] border-border bg-background px-3.5">
            {compatFormats.map((fmt) => {
              const unsupported = incompatibleSet.has(fmt.value);
              return (
                <li
                  key={fmt.value}
                  className="flex items-center justify-between py-2 text-(length:--text-xs)"
                >
                  <span className="text-foreground">{fmt.label}</span>
                  <Badge size="sm" tone={unsupported ? 'warning' : 'success'}>
                    {unsupported ? '不支持导出' : '支持'}
                  </Badge>
                </li>
              );
            })}
          </ul>
        </div>
      </div>
    </DrawerContent>
  );
}
