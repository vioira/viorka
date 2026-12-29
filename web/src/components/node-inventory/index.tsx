import { Terminal } from 'lucide-react';
import { type ReactNode, type RefCallback, useCallback, useMemo } from 'react';
import { useOutletContext } from 'react-router';
import { nodeKind, nodeRegion, originMigrationLabels } from '@/api/nodes';
import { filesystemUsagePercent } from '@/api/telemetry';
import { billableTraffic } from '@/api/traffic';
import { Button } from '@/components/arc/button/button';
import type { EmptyStatesProps } from '@/components/empty-states';
import NodeSummaryTable, { type SummaryNode } from '@/components/node-summary-table';
import { NodeInstallDialog } from '@/components/registration/NodeInstallDialog';
import { NodeCardObserver } from '@/hooks/node-card-observer';
import { useSharedClock } from '@/hooks/use-clock';
import { useListItemState } from '@/hooks/use-list-return';
import type { ListedNode } from '@/hooks/use-nodes';
import type { PanelContext } from '@/layouts/PanelContext';
import { formatBytes, formatQuotaBytes, GB } from '@/utils/byte-units';
import {
  nodeCost,
  nodeExpiry,
  nodeExpiryCompact,
  nodeLastSeenCompact,
  nodeUptimeParts,
} from '@/utils/node-assets';
import { formatSoftwareVersion } from '@/utils/software-version';

const SEVEN_DAYS_MS = 7 * 86400000;

function nodeExpiryTone(
  expiresAt: string | undefined,
  now: number,
): 'normal' | 'warning' | 'danger' {
  if (!expiresAt) return 'normal';
  const ms = Date.parse(expiresAt);
  if (!Number.isFinite(ms)) return 'normal';
  if (ms <= now) return 'danger';
  if (ms - now <= SEVEN_DAYS_MS) return 'warning';
  return 'normal';
}

export function useSummaryNodes(nodes: ListedNode[]): SummaryNode[] {
  const origin = useListItemState();
  const panel = useOutletContext<PanelContext | null>();
  const showTCPProbes = panel?.panelSettings?.settings.tcp_probe_display_targets?.length !== 0;
  const now = useSharedClock(10_000);
  return useMemo(
    () =>
      nodes.map((node) => {
        const uptime = nodeUptimeParts(node, now);
        const metrics = node.metrics;
        const online = node.state === 'online';
        const fastFresh = online && !!metrics && now < Date.parse(metrics.expires_at);
        const fullFresh =
          online && !!metrics?.full_expires_at && now < Date.parse(metrics.full_expires_at);
        const ipFresh =
          online && !!metrics?.ip_expires_at && now < Date.parse(metrics.ip_expires_at);
        const ipv4 = (ipFresh && metrics.ipv4) || node.inventory?.public_ipv4 || undefined;
        const ipv6 = (ipFresh && metrics.ipv6) || node.inventory?.public_ipv6 || undefined;
        const domain = node.domain || undefined;
        const publicHost = domain || ipv4 || ipv6 || undefined;
        const loads = fullFresh
          ? [metrics.load_1, metrics.load_5, metrics.load_15].filter((v) => v !== undefined)
          : [];
        const probes = metrics?.tcp_probes;
        const freshProbes =
          probes && now > 0 && now < Date.parse(probes.expires_at) ? probes : null;
        return {
          id: node.id,
          name: node.name,
          group: node.categories?.find((c) => c.kind === 'group') ?? null,
          tags: node.categories?.filter((c) => c.kind === 'tag') ?? [],
          linkState: /^\/nodes\/?$/.test(origin.listReturn.pathname) ? origin : undefined,
          href: `/nodes/${encodeURIComponent(node.id)}`,
          countryCode: node.location?.country_code,
          os: node.inventory?.os_name || node.os,
          arch: node.arch || undefined,
          agentVersion: node.agent_version || undefined,
          engine_capable: node.engine_capable,
          publicHost,
          ipv4,
          ipv6,
          domain,
          region: nodeRegion(node.location),
          kind: nodeKind(node.kind),
          state: node.state,
          uptime: uptime.duration,
          uptimeSampleHint: uptime.sampleHint,
          lastSeenShort: nodeLastSeenCompact(node.last_seen_at, now),
          cost: nodeCost(node.billing),
          expiry: nodeExpiry(node.billing, now),
          expiryDate: nodeExpiryCompact(node.billing, now),
          expiryTone: nodeExpiryTone(node.billing?.expires_at, now),
          migrationLabel: node.origin_migration && originMigrationLabels[node.origin_migration],
          installAction:
            node.state === 'pending' ? (
              <NodeInstallDialog
                node={node}
                trigger={
                  <Button
                    size="sm"
                    variant="secondary"
                    data-card-interactive="1"
                    onClick={(event) => event.stopPropagation()}
                  >
                    <Terminal size={14} strokeWidth={1.75} aria-hidden="true" />
                    查看安装命令
                  </Button>
                }
              />
            ) : undefined,
          last_seen_at: node.last_seen_at,
          engines: node.engines?.map(
            (engine) =>
              `${({ xray: 'Xray', realm: 'Realm' } as Record<string, string>)[engine.name] ?? engine.name}${engine.verification_pending ? '（待核对）' : engine.version ? ` ${formatSoftwareVersion(engine.version)}` : ''}`,
          ),
          engineItems: node.engines?.map((engine) => ({
            label: `${({ xray: 'Xray', realm: 'Realm' } as Record<string, string>)[engine.name] ?? engine.name}${engine.version ? ` ${formatSoftwareVersion(engine.version)}` : ''}`,
            verificationPending: engine.verification_pending,
          })),
          cpu: fastFresh ? metrics.cpu : null,
          cpuCores: node.cpu_cores,
          load1: fullFresh ? (metrics.load_1 ?? null) : null,
          loadSummary: loads.length ? loads.map((v) => v.toFixed(2)).join(' / ') : undefined,
          memory: fastFresh ? metrics.memory : null,
          ramUsedLabel: fastFresh && metrics.ram_used ? formatBytes(metrics.ram_used) : undefined,
          ramTotalLabel: metrics?.ram_total ? formatBytes(metrics.ram_total) : undefined,
          disk: fullFresh
            ? filesystemUsagePercent(metrics.disk_used, metrics.disk_available)
            : null,
          diskUsedLabel:
            fullFresh && metrics.disk_used ? formatBytes(metrics.disk_used) : undefined,
          diskTotalLabel: metrics?.disk_total ? formatBytes(metrics.disk_total) : undefined,
          tcpProbes:
            showTCPProbes && (online || node.state === 'offline') ? freshProbes : undefined,
          ...nodeDailyTraffic(node, now),
        };
      }),
    [nodes, now, showTCPProbes, origin],
  );
}

export default function NodeInventory({
  nodes,
  observe,
  loaded,
  loading,
  emptyMessage,
  emptyState,
  framed = false,
  plain = false,
  showAll = true,
  selectable = false,
  batchMode = false,
  selectedKeys,
  onSelectionChange,
  onRowClick,
  onFilterByGroup,
  onFilterByTag,
  renderCategoryEditor,
  headerAction,
}: {
  nodes: ListedNode[];
  observe?: RefCallback<HTMLElement>;
  loaded: boolean;
  loading: boolean;
  emptyMessage?: string;
  emptyState?: Omit<EmptyStatesProps, 'title'>;
  framed?: boolean;
  plain?: boolean;
  showAll?: boolean;
  selectable?: boolean;
  batchMode?: boolean;
  selectedKeys?: string[];
  onSelectionChange?: (keys: string[]) => void;
  onRowClick?: (node: ListedNode) => void;
  onFilterByGroup?: (groupId: string) => void;
  onFilterByTag?: (tagId: string) => void;
  renderCategoryEditor?: (node: ListedNode) => ReactNode;
  headerAction?: ReactNode;
}) {
  const byId = useMemo(() => new Map(nodes.map((node) => [node.id, node])), [nodes]);
  const handleRowClick = useCallback(
    (summaryNode: { id: string }) => {
      if (!onRowClick) return;
      const raw = byId.get(summaryNode.id);
      if (raw) onRowClick(raw);
    },
    [byId, onRowClick],
  );
  const handleRenderCategoryEditor = useCallback(
    (summaryNode: { id: string }) => {
      if (!renderCategoryEditor) return null;
      const raw = byId.get(summaryNode.id);
      return raw ? renderCategoryEditor(raw) : null;
    },
    [byId, renderCategoryEditor],
  );
  const summaryNodes = useSummaryNodes(nodes);
  const table = (
    <NodeSummaryTable
      framed={framed}
      plain={plain}
      loaded={loaded}
      emptyState={emptyState}
      showAll={showAll}
      loading={loading}
      selectable={selectable}
      batchMode={batchMode}
      selectedKeys={selectedKeys}
      onSelectionChange={onSelectionChange}
      headerAction={headerAction}
      onRowClick={onRowClick ? handleRowClick : undefined}
      onFilterByGroup={onFilterByGroup}
      onFilterByTag={onFilterByTag}
      renderCategoryEditor={renderCategoryEditor ? handleRenderCategoryEditor : undefined}
      nodes={summaryNodes}
      emptyMessage={emptyMessage ?? '暂无节点'}
    />
  );
  return <NodeCardObserver.Provider value={observe}>{table}</NodeCardObserver.Provider>;
}

export function nodeDailyTraffic(node: ListedNode, now: number) {
  const metrics = node.metrics;
  const record = metrics?.daily_traffic;
  const daily =
    record && now >= Date.parse(record.day_start) && now < Date.parse(record.day_end)
      ? record
      : undefined;
  const mode = metrics?.traffic_billing_mode;
  const dailyUsed =
    daily && mode ? billableTraffic(daily.rx_bytes, daily.tx_bytes, mode) : undefined;
  const monthlyUsed =
    node.state === 'online' && mode && now < Date.parse(metrics.expires_at)
      ? billableTraffic(metrics.period_rx_bytes, metrics.period_tx_bytes, mode)
      : undefined;
  const quota = BigInt(metrics?.quota_bytes ?? '0');
  const quotaBasis = monthlyUsed ?? dailyUsed;
  const quotaScopeLabel = monthlyUsed !== undefined ? '本月' : '今日';
  const quotaPercent =
    quotaBasis !== undefined && quota > 0n
      ? Number((quotaBasis * 1000n + quota / 2n) / quota) / 10
      : null;
  const billingModeLabel =
    (mode
      ? { both: '双向计费', inbound: '仅入站计费', outbound: '仅出站计费' }[mode]
      : undefined) ?? '双向计费';
  return {
    dailyTraffic: daily,
    traffic: daily ? Number(BigInt(daily.rx_bytes) + BigInt(daily.tx_bytes)) / GB : null,
    trafficUnlimited: metrics?.quota_bytes === '0',
    trafficQuotaPercent: quotaPercent,
    trafficQuotaSummary:
      quotaPercent !== null && quotaBasis !== undefined && quota > 0n
        ? `${quotaScopeLabel}计费流量 ${formatBytes(quotaBasis.toString())} / 配额 ${formatQuotaBytes(quota)}（${billingModeLabel}）`
        : undefined,
    trafficUploadLabel: daily ? formatBytes(daily.tx_bytes) : undefined,
    trafficDownloadLabel: daily ? formatBytes(daily.rx_bytes) : undefined,
    monthlyTrafficLabel:
      monthlyUsed !== undefined ? formatBytes(monthlyUsed.toString()) : undefined,
  };
}
