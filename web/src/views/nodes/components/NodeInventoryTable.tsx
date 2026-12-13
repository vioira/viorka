import { ArrowDown, ArrowUp } from 'lucide-react';
import { type ReactNode, type RefCallback, useCallback, useMemo } from 'react';
import { Link } from 'react-router';
import { nodeEngineLabel } from '@/api/nodes';
import { Badge, type BadgeTone } from '@/components/arc/badge/badge';
import { CountryFlag } from '@/components/country-flag';
import DataTable, { type DataColumn } from '@/components/data-table';
import type { EmptyStatesProps } from '@/components/empty-states';
import { useSummaryNodes } from '@/components/node-inventory';
import type { SummaryNode } from '@/components/node-summary-table';
import type { ListedNode } from '@/hooks/use-nodes';
import { formatSoftwareVersion } from '@/utils/software-version';
import { usageColor } from '@/utils/usage-tone';

const NODE_STATUS_META: Record<string, { label: string; tone: BadgeTone }> = {
  online: { label: '在线', tone: 'success' },
  offline: { label: '离线', tone: 'danger' },
  pending: { label: '待注册', tone: 'warning' },
  disabled: { label: '已禁用', tone: 'neutral' },
  degraded: { label: '受限', tone: 'warning' },
};

type NodeTableRow = {
  id: string;
  name: string;
  state: string;
  cpu: number | null;
  memory: number | null;
  disk: number | null;
  agentVersion: string;
  raw: ListedNode;
  summary: SummaryNode;
};

function UsageCell({ percent, detail }: { percent: number | null | undefined; detail?: string }) {
  if (percent == null || !Number.isFinite(percent)) {
    return <span className="text-text-muted tabular-nums">—</span>;
  }
  const color = usageColor(percent);
  return (
    <div className="min-w-20 space-y-1 tabular-nums">
      <div className="flex items-center justify-between gap-2 text-(length:--text-xs)">
        <span className="font-medium text-foreground">{Math.round(percent)}%</span>
      </div>
      <div className="h-1 w-full overflow-hidden rounded-full bg-surface-muted">
        <div
          className="h-full rounded-full"
          style={{ width: `${Math.max(0, Math.min(100, percent))}%`, backgroundColor: color }}
        />
      </div>
      {detail && (
        <div className="truncate text-(length:--text-xs) text-text-secondary">{detail}</div>
      )}
    </div>
  );
}

/** High-density horizontal comparison table for nodes inventory. */
export default function NodeInventoryTable({
  nodes,
  observe,
  loaded,
  loading,
  selectable = false,
  selectedKeys,
  onSelectionChange,
  onRowClick,
  onFilterByGroup,
  renderCategoryEditor,
  emptyMessage = '暂无节点',
  emptyState,
}: {
  nodes: ListedNode[];
  observe?: RefCallback<HTMLElement>;
  loaded: boolean;
  loading: boolean;
  selectable?: boolean;
  selectedKeys?: string[];
  onSelectionChange?: (keys: string[]) => void;
  onRowClick?: (node: ListedNode) => void;
  onFilterByGroup?: (groupId: string) => void;
  renderCategoryEditor?: (node: ListedNode) => ReactNode;
  emptyMessage?: string;
  emptyState?: Omit<EmptyStatesProps, 'title'>;
}) {
  const summaries = useSummaryNodes(nodes);
  const byId = useMemo(() => new Map(nodes.map((node) => [node.id, node])), [nodes]);

  const rows = useMemo<NodeTableRow[]>(
    () =>
      summaries.map((summary) => {
        const raw = byId.get(summary.id) as ListedNode;
        return {
          id: summary.id,
          name: summary.name || summary.id,
          state: summary.state,
          cpu: summary.cpu,
          memory: summary.memory,
          disk: summary.disk ?? null,
          agentVersion: summary.agentVersion ?? '',
          raw,
          summary,
        };
      }),
    [summaries, byId],
  );

  const handleRowClick = useCallback(
    (row: NodeTableRow) => {
      onRowClick?.(row.raw);
    },
    [onRowClick],
  );

  const columns: DataColumn<NodeTableRow>[] = [
    {
      key: 'name',
      label: '节点',
      sortable: false,
      mobileRole: 'title',
      render: (_, row) => (
        <div className="min-w-36 space-y-1 wrap-anywhere">
          {observe && (
            <span data-node-id={row.id} ref={observe} className="sr-only" aria-hidden="true" />
          )}
          <div className="flex items-center gap-1.5">
            <CountryFlag code={row.summary.countryCode} />
            <Link
              state={row.summary.linkState}
              to={row.summary.href ?? `/nodes/${encodeURIComponent(row.id)}`}
              className="font-medium text-foreground hover:text-accent hover:underline"
            >
              {row.name}
            </Link>
            <Badge size="sm" tone="neutral">
              {row.summary.kind}
            </Badge>
          </div>
          {row.summary.migrationLabel && (
            <div className="text-(length:--text-xs) text-warning">{row.summary.migrationLabel}</div>
          )}
        </div>
      ),
    },
    {
      key: 'state',
      label: '状态',
      sortable: false,
      mobileRole: 'status',
      render: (_, row) => {
        const meta = NODE_STATUS_META[row.state] ?? { label: row.state, tone: 'neutral' as const };
        return (
          <div className="space-y-1 tabular-nums">
            <Badge size="sm" dot pill tone={meta.tone}>
              {meta.label}
            </Badge>
            {row.summary.installAction ?? (
              <div className="text-(length:--text-xs) text-text-secondary">
                {row.state === 'online'
                  ? `运行 ${row.summary.uptime}`
                  : row.state === 'pending'
                    ? '未连接'
                    : row.summary.lastSeenShort || row.summary.uptime}
              </div>
            )}
          </div>
        );
      },
    },
    {
      key: 'region',
      label: '地区与地址',
      sortable: false,
      mobileRole: 'subtitle',
      render: (_, row) => (
        <div className="min-w-28 space-y-0.5 text-(length:--text-xs) wrap-anywhere">
          <div className="text-foreground">{row.summary.region || '未知地区'}</div>
          {row.summary.publicHost && (
            <div className="font-mono text-text-secondary tabular-nums">
              {row.summary.publicHost}
            </div>
          )}
        </div>
      ),
    },
    {
      key: 'cpu',
      label: 'CPU',
      sortable: false,
      numeric: true,
      render: (_, row) => (
        <UsageCell
          percent={row.cpu}
          detail={
            row.summary.cpuCores
              ? `${row.summary.cpuCores} 核${row.summary.load1 != null ? ` / ${row.summary.load1.toFixed(2)}` : ''}`
              : row.summary.load1 != null
                ? `负载 ${row.summary.load1.toFixed(2)}`
                : undefined
          }
        />
      ),
    },
    {
      key: 'memory',
      label: '内存',
      sortable: false,
      numeric: true,
      render: (_, row) => (
        <UsageCell
          percent={row.memory}
          detail={
            row.summary.ramUsedLabel && row.summary.ramTotalLabel
              ? `${row.summary.ramUsedLabel} / ${row.summary.ramTotalLabel}`
              : row.summary.ramTotalLabel
          }
        />
      ),
    },
    {
      key: 'disk',
      label: '磁盘',
      sortable: false,
      numeric: true,
      render: (_, row) => (
        <UsageCell
          percent={row.disk}
          detail={
            row.summary.diskUsedLabel && row.summary.diskTotalLabel
              ? `${row.summary.diskUsedLabel} / ${row.summary.diskTotalLabel}`
              : row.summary.diskTotalLabel
          }
        />
      ),
    },
    {
      key: 'traffic',
      label: '今日流量',
      sortable: false,
      numeric: true,
      render: (_, row) => {
        const up = row.summary.trafficUploadLabel;
        const down = row.summary.trafficDownloadLabel;
        if (!up && !down) {
          return <span className="text-text-muted tabular-nums">—</span>;
        }
        return (
          <div className="min-w-28 space-y-0.5 text-(length:--text-xs) tabular-nums">
            <div className="flex items-center gap-2 text-foreground">
              <span className="inline-flex items-center gap-0.5">
                <ArrowUp size={11} strokeWidth={1.75} aria-hidden="true" />
                {up ?? '—'}
              </span>
              <span className="inline-flex items-center gap-0.5 text-text-secondary">
                <ArrowDown size={11} strokeWidth={1.75} aria-hidden="true" />
                {down ?? '—'}
              </span>
            </div>
            {row.summary.trafficQuotaPercent != null && (
              <div className="text-text-secondary">
                已用 {row.summary.trafficQuotaPercent.toFixed(1)}%
              </div>
            )}
          </div>
        );
      },
    },
    {
      key: 'agentVersion',
      label: 'Agent 与引擎',
      sortable: false,
      render: (_, row) => (
        <div className="min-w-28 space-y-1 text-(length:--text-xs)">
          <div className="font-mono text-foreground tabular-nums">
            {row.agentVersion ? formatSoftwareVersion(row.agentVersion) : '待注册'}
          </div>
          {row.state === 'online' && row.raw.engine_capable !== undefined && (
            <div className="text-text-secondary">{nodeEngineLabel(row.raw)}</div>
          )}
          {row.summary.engineItems && row.summary.engineItems.length > 0 && (
            <div className="flex flex-wrap gap-1">
              {row.summary.engineItems.map((engine) => (
                <Badge
                  key={engine.label}
                  size="sm"
                  tone={engine.verificationPending ? 'warning' : 'neutral'}
                >
                  {engine.label}
                </Badge>
              ))}
            </div>
          )}
        </div>
      ),
    },
    {
      key: 'expirySort',
      label: '到期日',
      sortable: false,
      render: (_, row) => (
        <div className="min-w-24 space-y-0.5 text-(length:--text-xs) tabular-nums">
          <div
            className={
              row.summary.expiryTone === 'danger'
                ? 'font-medium text-danger'
                : row.summary.expiryTone === 'warning'
                  ? 'font-medium text-warning'
                  : 'text-foreground'
            }
          >
            {row.summary.expiryDate}
          </div>
          {row.summary.cost && <div className="text-text-secondary">{row.summary.cost}</div>}
        </div>
      ),
    },
    {
      key: 'groupName',
      label: '分组与操作',
      sortable: false,
      mobileRole: 'actions',
      render: (_, row) => {
        const group = row.summary.group;
        return (
          <div className="flex flex-wrap items-center gap-1.5">
            {group ? (
              onFilterByGroup ? (
                <button
                  type="button"
                  className="rounded-full border border-border-subtle bg-surface-muted px-2 py-0.5 text-(length:--text-xs) text-foreground hover:border-border-strong"
                  onClick={() => onFilterByGroup(group.id)}
                >
                  {group.name}
                </button>
              ) : (
                <Badge size="sm" tone="neutral">
                  {group.name}
                </Badge>
              )
            ) : (
              <span className="text-(length:--text-xs) text-text-muted">未分组</span>
            )}
            {renderCategoryEditor?.(row.raw)}
          </div>
        );
      },
    },
  ];

  return (
    <DataTable
      caption="节点列表"
      rows={rows}
      columns={columns}
      rowKey="id"
      loading={loading}
      loaded={loaded}
      stickyFirstColumn
      selectable={selectable}
      selectedKeys={selectedKeys}
      onSelectionChange={onSelectionChange}
      onRowClick={onRowClick ? handleRowClick : undefined}
      columnControls={{
        storageKey: 'viorka.columns.nodes',
        alwaysVisible: ['name', 'state'],
      }}
      itemName={{ one: '台节点', other: '台节点' }}
      emptyMessage={emptyMessage}
      emptyState={emptyState}
    />
  );
}
