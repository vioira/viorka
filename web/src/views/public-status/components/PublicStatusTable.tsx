import { ArrowDown, ArrowUp } from 'lucide-react';
import { useMemo } from 'react';
import { Link } from 'react-router';
import type { StatusNode } from '@/api/public-status';
import { Badge } from '@/components/arc/badge/badge';
import { CountryFlag } from '@/components/country-flag';
import DataTable, { type DataColumn } from '@/components/data-table';
import { NodeOSIcon } from '@/components/node-os-icon';
import { usageColor } from '@/utils/usage-tone';
import {
  bytes,
  fixed,
  percent,
  periodUsage,
  renew,
  speed,
  stamp,
  statusFastFresh,
  statusFullFresh,
} from '../format';

type PublicStatusTableRow = {
  id: string;
  alias: string;
  cpu: number | null;
  ram: number | null;
  disk: number | null;
  rate: number | null;
  load: number | null;
  staleSlow: string | null;
  node: StatusNode;
  ramUsed: string | null;
  ramTotal: string | null;
  diskUsed: string | null;
  diskTotal: string | null;
  rxRate: number | null;
  txRate: number | null;
  usage: bigint | null;
  quota: bigint | null;
  usedPercent: number | null;
  uptimeText: string;
  renewText: string;
};

function PercentCell({ value, detail }: { value: number | null; detail?: string }) {
  if (value == null || !Number.isFinite(value)) {
    return (
      <div className="text-text-muted tabular-nums">
        —{detail && <div className="text-(length:--text-xs) text-text-secondary">{detail}</div>}
      </div>
    );
  }
  const color = usageColor(value);
  return (
    <div className="min-w-18 space-y-1 tabular-nums">
      <div className="text-(length:--text-xs) font-medium text-foreground">{percent(value)}</div>
      <div className="h-1 w-full overflow-hidden rounded-full bg-surface-muted">
        <div
          className="h-full rounded-full"
          style={{ width: `${Math.max(0, Math.min(100, value))}%`, backgroundColor: color }}
        />
      </div>
      {detail && <div className="text-(length:--text-xs) text-text-secondary">{detail}</div>}
    </div>
  );
}

/** High-density compact comparison table for public status nodes. */
export default function PublicStatusTable({
  nodes,
  showBilling,
  now,
  loading = false,
  link = true,
  backSearch,
}: {
  nodes: StatusNode[];
  showBilling: boolean;
  now: number;
  loading?: boolean;
  link?: boolean;
  backSearch?: string;
}) {
  const rows = useMemo<PublicStatusTableRow[]>(
    () =>
      nodes.map((n) => {
        const fresh = n.online && statusFastFresh(n, now);
        const f = fresh ? n.fast : null;
        const d = statusFullFresh(n, now) && n.online ? n.full : null;
        const ram =
          f?.ram_used != null && Number(f.ram_total) > 0
            ? (Number(f.ram_used) / Number(f.ram_total)) * 100
            : null;
        const disk =
          d?.disk_used != null &&
          d.disk_available != null &&
          Number(d.disk_used) + Number(d.disk_available) > 0
            ? (100 * Number(d.disk_used)) / (Number(d.disk_used) + Number(d.disk_available))
            : null;
        const rxRate = f?.rx ?? null;
        const txRate = f?.tx ?? null;
        const rate = rxRate != null && txRate != null ? rxRate + txRate : null;
        const usage = periodUsage(n.fast, now);
        const quota = n.fast?.quota == null ? null : BigInt(n.fast.quota);
        const usedPercent =
          usage != null && quota && quota > 0n
            ? Math.min(100, Math.round((100 * Number(usage)) / Number(quota)))
            : null;
        const showDays = n.uptime != null && n.uptime >= 86400;
        const age = n.uptime == null ? null : Math.floor(n.uptime / (showDays ? 86400 : 3600));
        return {
          id: n.id,
          alias: n.alias,
          load: d?.load1 ?? null,
          staleSlow: !d && n.full ? stamp(n.full.sampled_at) : null,
          cpu: f?.cpu ?? null,
          ram,
          disk,
          rate,
          node: n,
          ramUsed: f?.ram_used ?? null,
          ramTotal: f?.ram_total ?? null,
          diskUsed: d?.disk_used ?? null,
          diskTotal: d?.disk_total ?? null,
          rxRate,
          txRate,
          usage,
          quota,
          usedPercent,
          uptimeText: age == null ? '—' : `${age} ${showDays ? '天' : '小时'}`,
          renewText: renew(n.expires, now),
        };
      }),
    [nodes, now],
  );

  const columns: DataColumn<PublicStatusTableRow>[] = [
    {
      key: 'alias',
      label: '节点',
      sortable: false,
      mobileRole: 'title',
      render: (_, row) => {
        const n = row.node;
        return (
          <div className="min-w-0 space-y-1 wrap-anywhere md:min-w-40">
            <div className="relative flex items-center gap-1.5">
              <CountryFlag code={n.country} />
              {link ? (
                <Link
                  className="min-w-0 font-medium text-foreground hover:text-(--accent-strong) hover:underline max-sm:after:absolute max-sm:after:-inset-y-3 max-sm:after:inset-x-0"
                  to={`/status/${encodeURIComponent(n.id)}`}
                  state={{ backSearch }}
                >
                  {n.alias}
                </Link>
              ) : (
                <span className="font-medium text-foreground">{n.alias}</span>
              )}
              <NodeOSIcon os={n.os} />
            </div>
            <div className="flex flex-wrap items-center gap-1">
              {n.group && (
                <Badge
                  size="sm"
                  tone="neutral"
                  className="max-w-full whitespace-normal! leading-normal!"
                >
                  {n.group}
                </Badge>
              )}
              {n.ipv4 && (
                <Badge size="sm" tone="success" outline>
                  V4
                </Badge>
              )}
              {n.ipv6 && (
                <Badge size="sm" tone="success" outline>
                  V6
                </Badge>
              )}
            </div>
          </div>
        );
      },
    },
    {
      key: 'onlineSort',
      label: '状态与在线',
      sortable: false,
      mobileRole: 'status',
      render: (_, row) => {
        const stale = row.staleSlow || (row.node.fast && !statusFastFresh(row.node, now));
        return (
          <div className="space-y-1 tabular-nums">
            <Badge size="sm" dot tone={!row.node.online ? 'danger' : stale ? 'warning' : 'success'}>
              {!row.node.online ? '离线' : stale ? '采样过期' : '在线'}
            </Badge>
            <div className="text-(length:--text-xs) text-text-secondary">运行 {row.uptimeText}</div>
          </div>
        );
      },
    },
    {
      key: 'cpu',
      label: 'CPU / 负载',
      sortable: false,
      numeric: true,
      render: (_, row) => (
        <PercentCell
          value={row.cpu}
          detail={
            row.staleSlow
              ? `负载采样已过期，上次 ${fixed(row.node.full?.load1)}（${row.staleSlow}）`
              : row.load != null
                ? `负载 ${fixed(row.load)}${row.node.cpu_cores ? ` / ${row.node.cpu_cores} 核` : ''}`
                : row.node.cpu_cores
                  ? `${row.node.cpu_cores} 核`
                  : undefined
          }
        />
      ),
    },
    {
      key: 'ram',
      label: '内存',
      sortable: false,
      numeric: true,
      render: (_, row) => (
        <PercentCell
          value={row.ram}
          detail={
            row.ramUsed && row.ramTotal
              ? `${bytes(row.ramUsed)} / ${bytes(row.ramTotal)}`
              : undefined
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
        <PercentCell
          value={row.disk}
          detail={
            row.staleSlow
              ? `磁盘采样已过期，上次 ${bytes(row.node.full?.disk_used)} / ${bytes(row.node.full?.disk_total)}（${row.staleSlow}）`
              : row.diskUsed && row.diskTotal
                ? `${bytes(row.diskUsed)} / ${bytes(row.diskTotal)}`
                : undefined
          }
        />
      ),
    },
    {
      key: 'rate',
      label: '实时带宽',
      sortable: false,
      numeric: true,
      width: '8rem',
      render: (_, row) =>
        row.rate == null ? (
          <span className="text-text-muted tabular-nums">—</span>
        ) : (
          <div className="space-y-0.5 whitespace-nowrap text-(length:--text-xs) tabular-nums">
            <div className="flex items-center justify-end gap-1.5 text-foreground">
              <ArrowUp size={11} aria-hidden="true" />
              <span>{speed(row.txRate)}</span>
            </div>
            <div className="flex items-center justify-end gap-1.5 text-text-secondary">
              <ArrowDown size={11} aria-hidden="true" />
              <span>{speed(row.rxRate)}</span>
            </div>
          </div>
        ),
    },
    {
      key: 'traffic',
      label: '周期 / 累计流量',
      sortable: false,
      numeric: true,
      render: (_, row) => (
        <div className="min-w-28 space-y-0.5 text-(length:--text-xs) tabular-nums">
          <div className="text-foreground">
            {row.usage != null
              ? row.quota && row.quota > 0n
                ? `${bytes(row.usage.toString())} / ${bytes(row.quota.toString())}`
                : bytes(row.usage.toString())
              : '—'}
          </div>
          {row.usedPercent != null ? (
            <div className="text-text-secondary">配额已用 {row.usedPercent}%</div>
          ) : row.node.lifetime ? (
            <div className="text-text-secondary">
              累计 {bytes((BigInt(row.node.lifetime.rx) + BigInt(row.node.lifetime.tx)).toString())}
            </div>
          ) : null}
        </div>
      ),
    },
    ...(showBilling
      ? ([
          {
            key: 'expiresSort',
            label: '到期',
            sortable: false,
            render: (_, row) => (
              <span className="text-(length:--text-xs) text-text-secondary tabular-nums">
                {row.renewText}
              </span>
            ),
          },
        ] satisfies DataColumn<PublicStatusTableRow>[])
      : []),
  ];

  return (
    <DataTable
      caption="公开节点状态表"
      loading={loading}
      rows={rows}
      columns={columns}
      rowKey="id"
      stickyFirstColumn
      columnControls={{
        storageKey: 'viorka.columns.public-status',
        alwaysVisible: ['alias', 'onlineSort'],
      }}
      itemName={{ one: '台公开节点', other: '台公开节点' }}
    />
  );
}
