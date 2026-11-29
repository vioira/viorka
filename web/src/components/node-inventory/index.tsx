import { Terminal } from 'lucide-react';
import { type ReactNode, useEffect, useState } from 'react';
import { isStale } from '@/api/monitoring';
import { nodeKind, nodeRegion, originMigrationLabels } from '@/api/nodes';
import {
  decimalBytes,
  decimalPercent,
  filesystemUsagePercent,
  telemetryStale,
} from '@/api/telemetry';
import { billableTraffic } from '@/api/traffic';
import { Button } from '@/components/arc/button/button';
import type { EmptyStatesProps } from '@/components/empty-states';
import NodeSummaryTable, { type SummaryNodeProbe } from '@/components/node-summary-table';
import { NodeInstallDialog } from '@/components/registration/NodeInstallDialog';
import type { ListedNode } from '@/hooks/use-nodes';
import {
  nodeCost,
  nodeExpiry,
  nodeExpiryCompact,
  nodeLastSeenCompact,
  nodeUptimeParts,
} from '@/utils/node-assets';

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

export default function NodeInventory({
  nodes,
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
  const [now, setNow] = useState(0);
  useEffect(() => {
    setNow(Date.now());
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, []);
  const byId = new Map(nodes.map((node) => [node.id, node]));
  return (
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
      onRowClick={
        onRowClick
          ? (summaryNode) => {
              const raw = byId.get(summaryNode.id);
              if (raw) onRowClick(raw);
            }
          : undefined
      }
      onFilterByGroup={onFilterByGroup}
      onFilterByTag={onFilterByTag}
      renderCategoryEditor={
        renderCategoryEditor
          ? (summaryNode) => {
              const raw = byId.get(summaryNode.id);
              return raw ? renderCategoryEditor(raw) : null;
            }
          : undefined
      }
      nodes={nodes.map((node) => {
        const uptime = nodeUptimeParts(node, now);
        const telemetry = node.monitoring?.telemetry;
        const control = node.monitoring?.telemetry_control;
        const fast = telemetry?.fast;
        const full = telemetry?.full;
        const summary = node.metricSummary;
        const stale =
          node.state !== 'online' ||
          (summary ? now >= Date.parse(summary.expires_at) : isStale(node.monitoring, now));
        const snapshotFastFresh =
          node.state === 'online' &&
          Boolean(telemetry && !telemetryStale(telemetry, 'fast', now, control));
        const fullFresh =
          node.state === 'online' &&
          Boolean(telemetry && !telemetryStale(telemetry, 'full', now, control));
        const publicIPFresh =
          node.state === 'online' &&
          Boolean(telemetry && !telemetryStale(telemetry, 'public_ip', now, control));
        const ipv4 =
          (publicIPFresh ? telemetry?.public_ip?.ipv4 : undefined) ||
          node.inventory?.public_ipv4 ||
          undefined;
        const ipv6 =
          (publicIPFresh ? telemetry?.public_ip?.ipv6 : undefined) ||
          node.inventory?.public_ipv6 ||
          undefined;
        const domain = node.domain || undefined;
        const publicHost = domain || ipv4 || ipv6 || undefined;
        const loadAvailable =
          fullFresh && Boolean(full && !full.errors.includes('load_unavailable'));
        const diskAvailable =
          fullFresh && Boolean(full && !full.errors.includes('disk_unavailable'));
        const loadValues = loadAvailable
          ? [full?.load_1, full?.load_5, full?.load_15].filter((v): v is number => v !== undefined)
          : [];
        return {
          id: node.id,
          name: node.name,
          group: node.categories?.find((c) => c.kind === 'group') ?? null,
          tags: node.categories?.filter((c) => c.kind === 'tag') ?? [],
          href: `/nodes/${encodeURIComponent(node.id)}`,
          countryCode: node.location?.country_code,
          os: node.inventory?.os_name || node.os,
          arch: node.arch || undefined,
          agentVersion: node.agent_version || undefined,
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
              `${({ xray: 'Xray', realm: 'Realm' } as Record<string, string>)[engine.name] ?? engine.name}${engine.verification_pending ? '（待核对）' : engine.version ? ` ${engine.version}` : ''}`,
          ),
          engineItems: node.engines?.map((engine) => ({
            label: `${({ xray: 'Xray', realm: 'Realm' } as Record<string, string>)[engine.name] ?? engine.name}${engine.version ? ` ${engine.version}` : ''}`,
            verificationPending: engine.verification_pending,
          })),
          cpu: stale
            ? null
            : summary
              ? summary.cpu
              : fast?.errors.includes('cpu_unavailable')
                ? null
                : (fast?.cpu_percent ?? null),
          cpuCores: node.cpu_cores,
          load1: loadAvailable ? (full?.load_1 ?? null) : null,
          loadSummary: loadValues.length
            ? loadValues.map((v) => v.toFixed(2)).join(' / ')
            : undefined,
          memory:
            stale || (!summary && fast?.errors.includes('memory_unavailable'))
              ? null
              : summary
                ? summary.memory
                : decimalPercent(fast?.ram_used, fast?.ram_total),
          ramUsedLabel:
            !stale &&
            snapshotFastFresh &&
            !summary &&
            !fast?.errors.includes('memory_unavailable') &&
            fast?.ram_used
              ? decimalBytes(fast.ram_used)
              : undefined,
          ramTotalLabel: fast?.ram_total ? decimalBytes(fast.ram_total) : undefined,
          disk: diskAvailable
            ? filesystemUsagePercent(full?.disk_used, full?.disk_available)
            : null,
          diskUsedLabel:
            diskAvailable && full?.disk_used ? decimalBytes(full.disk_used) : undefined,
          diskTotalLabel: full?.disk_total ? decimalBytes(full.disk_total) : undefined,
          tcpProbes: nodeTCPProbes(node, now, fullFresh),
          ...nodeDailyTraffic(node, now, snapshotFastFresh),
        };
      })}
      emptyMessage={emptyMessage ?? '暂无节点'}
    />
  );
}

function nodeTCPProbes(
  node: ListedNode,
  now: number,
  fullFresh: boolean,
): SummaryNodeProbe[] | undefined {
  if (node.state !== 'online') return undefined;
  const telemetry = node.monitoring?.telemetry;
  const live = node.metricSummary?.tcp_probes;
  const probesSummary = live === undefined ? telemetry?.tcp_probes : live;
  if (probesSummary !== undefined) {
    return probesSummary && now < Date.parse(probesSummary.expires_at)
      ? probesSummary.targets
      : undefined;
  }
  if (!fullFresh) return undefined;
  const probes = telemetry?.full?.tcp_probes?.targets;
  if (!probes?.length) return undefined;
  const configuredTargets = telemetry?.settings?.tcp_probe?.targets ?? [];
  const configuredNames = telemetry?.settings?.tcp_probe?.names ?? [];
  const nameByTarget = new Map(
    configuredTargets.map((target, index) => [target, configuredNames[index]?.trim() || '']),
  );
  return probes.map((probe) => ({
    name: nameByTarget.get(probe.target) || probe.target,
    target: probe.target,
    ping: probe.ping,
    loss: probe.loss,
  }));
}

export function nodeDailyTraffic(node: ListedNode, now: number, snapshotFastFresh = false) {
  const summary = node.metricSummary;
  const telemetry = node.monitoring?.telemetry;
  const record = summary ? summary.daily_traffic : telemetry?.daily_traffic;
  const daily =
    record && now >= Date.parse(record.day_start) && now < Date.parse(record.day_end)
      ? record
      : undefined;
  const settings = telemetry?.settings?.traffic;
  const mode =
    summary?.traffic_billing_mode ||
    settings?.billing_mode ||
    (telemetry?.settings ? 'both' : undefined);
  const dailyUsed =
    daily && mode ? billableTraffic(daily.rx_bytes, daily.tx_bytes, mode) : undefined;
  const fastTraffic =
    snapshotFastFresh && !telemetry?.fast?.errors.includes('traffic_unavailable')
      ? telemetry?.fast?.traffic
      : undefined;
  const monthlyUsed =
    mode &&
    fastTraffic &&
    (fastTraffic.rx_bytes !== undefined || fastTraffic.tx_bytes !== undefined)
      ? billableTraffic(fastTraffic.rx_bytes, fastTraffic.tx_bytes, mode)
      : undefined;
  const quota = BigInt(settings?.quota_bytes ?? '0');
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
    traffic: daily ? Number(BigInt(daily.rx_bytes) + BigInt(daily.tx_bytes)) / 1e9 : null,
    trafficUnlimited: telemetry?.settings !== undefined && quota === 0n,
    trafficQuotaPercent: quotaPercent,
    trafficQuotaSummary:
      quotaPercent !== null && quotaBasis !== undefined && quota > 0n
        ? `${quotaScopeLabel}计费流量 ${decimalBytes(quotaBasis.toString())} / 配额 ${decimalBytes(quota.toString())}（${billingModeLabel}）`
        : undefined,
    trafficUploadLabel: daily ? decimalBytes(daily.tx_bytes) : undefined,
    trafficDownloadLabel: daily ? decimalBytes(daily.rx_bytes) : undefined,
    monthlyTrafficLabel:
      monthlyUsed !== undefined ? decimalBytes(monthlyUsed.toString()) : undefined,
  };
}
