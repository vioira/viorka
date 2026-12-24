import { ArrowDown, ArrowUp, ChevronDown, ChevronRight } from 'lucide-react';
import { type ReactNode, useMemo } from 'react';
import type { StatusNode } from '@/api/public-status';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/arc/popover/popover';
import { CountryFlag } from '@/components/country-flag';
import DataTable, { type DataColumn } from '@/components/data-table';
import { NodeOSIcon } from '@/components/node-os-icon';
import { useOpenListItem } from '@/hooks/use-list-return';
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
import PublicNodeLink, { publicNodePath } from './PublicNodeLink';

type PublicStatusTableRow = {
  id: string;
  node: StatusNode;
  staleFast: string | null;
  staleSlow: string | null;
  ram: number | null;
  disk: number | null;
};

function compactUptime(seconds: number) {
  if (seconds >= 86400) return `${Math.floor(seconds / 86400)} 天`;
  if (seconds >= 3600) return `${Math.floor(seconds / 3600)} 小时`;
  if (seconds >= 60) return `${Math.floor(seconds / 60)} 分钟`;
  return `${Math.floor(seconds)} 秒`;
}

// Keep a shared unit only when both quantities are on the same scale.
function capacity(used: string | bigint, total: string | bigint) {
  const usedBytes = bytes(used);
  const [amount, unit] = usedBytes.split(' ');
  const limit = bytes(total);
  return `${unit === limit.split(' ')[1] ? amount : usedBytes} / ${limit}`;
}

function NodeCell({ node, link }: { node: StatusNode; link: boolean }) {
  const addresses = [node.ipv4 && 'IPv4', node.ipv6 && 'IPv6'].filter(Boolean).join(' / ');
  return (
    <div className="min-w-0 space-y-1" data-node-id={node.id}>
      <div className="flex min-w-0 items-center gap-1.5" title={node.alias}>
        <CountryFlag code={node.country} standalone />
        {link ? (
          <>
            <PublicNodeLink
              className="min-w-0 truncate font-medium text-foreground hover:text-(--accent-strong) hover:underline focus-visible:whitespace-normal focus-visible:wrap-anywhere"
              node={node}
            />
            <ChevronRight size={14} className="shrink-0 text-text-secondary" aria-hidden />
          </>
        ) : (
          <span className="min-w-0 font-medium wrap-anywhere text-foreground">{node.alias}</span>
        )}
      </div>
      <div className="flex items-center gap-2 text-(length:--text-xs) font-normal text-text-secondary">
        <span className="flex w-5 shrink-0 items-center justify-center" title={node.os}>
          <NodeOSIcon os={node.os} />
          <span className="sr-only">{node.os}</span>
        </span>
        {node.group && (
          <span className={link ? 'truncate' : 'min-w-0 wrap-anywhere'} title={node.group}>
            {node.group}
          </span>
        )}
        {addresses && <span className="shrink-0">{addresses}</span>}
      </div>
    </div>
  );
}

function StatusCell({ row }: { row: PublicStatusTableRow }) {
  const { node, staleFast, staleSlow } = row;
  const stale = staleFast || staleSlow;
  const label = !node.online ? '离线' : stale ? '采样过期' : '在线';
  const uptime = node.uptime == null ? '' : `运行 ${compactUptime(node.uptime)}`;
  const status = (
    <span className="flex flex-col items-start gap-1 text-(length:--text-xs) font-normal text-text-secondary tabular-nums @max-[621px]:items-end">
      <span className="inline-flex items-center gap-0.5">
        <Badge size="sm" pill dot tone={!node.online ? 'danger' : stale ? 'warning' : 'success'}>
          {label}
        </Badge>
        {stale && <ChevronDown size={12} aria-hidden />}
      </span>
      {uptime && (
        <span title={node.uptime_at ? stamp(node.uptime_at) : undefined}>
          {!node.online && <span className="sr-only @min-[1100px]:not-sr-only">上次</span>}
          {uptime}
        </span>
      )}
    </span>
  );
  if (!stale) return status;
  return (
    <Popover>
      <PopoverTrigger asChild>
        <Button
          type="button"
          size="sm"
          variant="ghost"
          aria-label={`${node.alias} ${label}${uptime ? `，${uptime}` : ''}，查看上次采样`}
          className="flex! px-0!"
        >
          {status}
        </Button>
      </PopoverTrigger>
      <PopoverContent
        aria-label="上次采样"
        className="space-y-3 text-(length:--text-sm) tabular-nums"
      >
        <p className="font-medium wrap-anywhere">{node.alias}</p>
        {staleFast && (
          <div className="space-y-1">
            <p className="text-text-secondary">面板接收快速指标 {staleFast}</p>
            {node.fast && (
              <p className="text-text-secondary">节点快速采样 {stamp(node.fast.sampled_at)}</p>
            )}
            <p>
              CPU {percent(node.fast?.cpu)}，内存 {percent(row.ram)}
            </p>
            <p>
              上行 {speed(node.fast?.tx)}，下行 {speed(node.fast?.rx)}
            </p>
          </div>
        )}
        {staleSlow && (
          <div className="space-y-1">
            <p className="text-text-secondary">面板接收完整指标 {staleSlow}</p>
            {node.full && (
              <p className="text-text-secondary">节点完整采样 {stamp(node.full.sampled_at)}</p>
            )}
            <p>
              磁盘 {percent(row.disk)}，负载 {fixed(node.full?.load1)}
            </p>
          </div>
        )}
      </PopoverContent>
    </Popover>
  );
}

function PercentCell({
  value,
  detail,
  stale,
}: {
  value: number | null | undefined;
  detail?: ReactNode;
  stale?: string | null;
}) {
  const known = value != null && Number.isFinite(value);
  return (
    <div className="space-y-1 text-(length:--text-xs) text-text-secondary tabular-nums @min-[621px]:ml-auto @min-[621px]:max-w-48">
      {known && !stale ? (
        <div className="flex items-center gap-2 @max-[621px]:flex-row-reverse">
          <div
            aria-hidden
            className="h-1.5 min-w-0 flex-1 overflow-hidden rounded-full bg-(--usage-track)"
          >
            <div
              className={`h-full rounded-full ${value > 0 ? 'min-w-px' : ''}`}
              style={{
                width: `${Math.max(0, Math.min(100, value))}%`,
                backgroundColor: usageColor(value),
              }}
            />
          </div>
          <strong className="min-w-[6ch] text-(length:--text-sm) font-medium text-foreground">
            {percent(value)}
          </strong>
        </div>
      ) : (
        <div title={stale || undefined}>{known ? `上次 ${percent(value)}` : '无读数'}</div>
      )}
      {detail && <div className="text-balance">{detail}</div>}
    </div>
  );
}

function BandwidthCell({ node, now }: { node: StatusNode; now: number }) {
  // The telemetry upload can still be current after the management link drops.
  const fast = statusFastFresh(node, now) ? node.fast : null;
  if (fast?.tx == null && fast?.rx == null) {
    return <span className="text-(length:--text-xs) text-text-secondary">无读数</span>;
  }
  return (
    <div className="grid w-fit max-w-full grid-cols-[auto_minmax(0,1fr)] items-center gap-1 text-(length:--text-xs) tabular-nums @min-[621px]:ml-auto">
      <ArrowUp size={14} className="text-(--traffic-upload)" aria-hidden />
      <span>
        <span className="sr-only">上行</span>
        {speed(fast.tx)}
      </span>
      <ArrowDown size={14} className="text-(--traffic-download)" aria-hidden />
      <span>
        <span className="sr-only">下行</span>
        {speed(fast.rx)}
      </span>
    </div>
  );
}

function TrafficCell({ node, now }: { node: StatusNode; now: number }) {
  const usage = periodUsage(node.fast, now);
  const quota = node.fast?.quota == null ? null : BigInt(node.fast.quota);
  const total = node.lifetime && BigInt(node.lifetime.rx) + BigInt(node.lifetime.tx);
  const limited = usage != null && quota != null && quota > 0n;
  return (
    <div className="space-y-1 text-(length:--text-xs) text-text-secondary tabular-nums">
      {usage != null && (
        <div className="font-medium text-foreground">
          {limited ? capacity(usage, quota) : `本期 ${bytes(usage)}`}
        </div>
      )}
      {limited ? (
        <div>配额已用 {Math.min(100, Math.round((100 * Number(usage)) / Number(quota)))}%</div>
      ) : total != null ? (
        <div className={usage == null ? 'font-medium text-foreground' : undefined}>
          累计 {bytes(total)}
        </div>
      ) : usage == null ? (
        '无记录'
      ) : null}
      {usage == null && node.lifetime?.partial && <div>记录不完整</div>}
      {usage != null && !!node.fast?.traffic_quality?.length && (
        <div className="text-(--status-warning-text)">本期统计不完整</div>
      )}
    </div>
  );
}

/** Explicit relative widths keep columns stable as samples and aliases change. */
export default function PublicStatusTable({
  nodes,
  showBilling,
  now,
  loading = false,
  link = true,
  toolbarStart,
}: {
  nodes: StatusNode[];
  showBilling: boolean | 'pending';
  now: number;
  loading?: boolean;
  link?: boolean;
  toolbarStart?: ReactNode;
}) {
  const openNode = useOpenListItem();
  const rows = useMemo<PublicStatusTableRow[]>(
    () =>
      nodes.map((node) => {
        const { fast, full } = node;
        const ram =
          fast?.ram_used != null && Number(fast.ram_total) > 0
            ? (Number(fast.ram_used) / Number(fast.ram_total)) * 100
            : null;
        const disk =
          full?.disk_used != null &&
          full.disk_available != null &&
          Number(full.disk_used) + Number(full.disk_available) > 0
            ? (100 * Number(full.disk_used)) /
              (Number(full.disk_used) + Number(full.disk_available))
            : null;
        return {
          id: node.id,
          node,
          staleFast:
            fast && (!node.online || !statusFastFresh(node, now))
              ? fast.received_at
                ? stamp(fast.received_at)
                : '未记录'
              : null,
          staleSlow:
            full && (!node.online || !statusFullFresh(node, now))
              ? full.received_at
                ? stamp(full.received_at)
                : '未记录'
              : null,
          ram,
          disk,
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
      width: 164,
      render: (_, row) => <NodeCell node={row.node} link={link} />,
    },
    {
      key: 'onlineSort',
      label: '状态',
      sortable: false,
      mobileRole: 'status',
      width: 108,
      render: (_, row) => <StatusCell row={row} />,
    },
    {
      key: 'cpu',
      label: 'CPU / 负载',
      sortable: false,
      numeric: true,
      width: 112,
      render: (_, { node, staleFast, staleSlow }) => (
        <PercentCell
          value={node.fast?.cpu}
          stale={staleFast}
          detail={
            staleSlow ? (
              <span
                title={`${node.online ? '负载采样已过期，' : ''}上次 ${fixed(node.full?.load1)}（${staleSlow}）`}
              >
                上次负载 {fixed(node.full?.load1)}
              </span>
            ) : node.full?.load1 != null ? (
              `负载 ${fixed(node.full.load1)}${node.cpu_cores ? ` / ${node.cpu_cores} 核` : ''}`
            ) : node.cpu_cores ? (
              `${node.cpu_cores} 核`
            ) : undefined
          }
        />
      ),
    },
    {
      key: 'ram',
      label: '内存',
      sortable: false,
      numeric: true,
      width: 120,
      render: (_, { node: { fast }, ram, staleFast }) => (
        <PercentCell
          value={ram}
          stale={staleFast}
          detail={
            fast?.ram_used && fast.ram_total ? capacity(fast.ram_used, fast.ram_total) : undefined
          }
        />
      ),
    },
    {
      key: 'disk',
      label: '磁盘',
      sortable: false,
      numeric: true,
      width: 120,
      render: (_, { node: { full, online }, disk, staleSlow }) => (
        <PercentCell
          value={disk}
          stale={
            staleSlow
              ? `${online ? '磁盘采样已过期，' : ''}上次 ${bytes(full?.disk_used)} / ${bytes(full?.disk_total)}（${staleSlow}）`
              : null
          }
          detail={
            full?.disk_used && full.disk_total
              ? capacity(full.disk_used, full.disk_total)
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
      width: 108,
      render: (_, row) => <BandwidthCell node={row.node} now={now} />,
    },
    {
      key: 'traffic',
      label: '周期 / 累计流量',
      sortable: false,
      numeric: true,
      width: 124,
      render: (_, row) => <TrafficCell node={row.node} now={now} />,
    },
    ...(showBilling
      ? ([
          {
            key: 'expiresSort',
            label: '到期',
            sortable: false,
            numeric: true,
            width: 100,
            render: (_, { node }) => {
              const remaining =
                showBilling === true && node.expires ? Date.parse(node.expires) - now : null;
              return (
                <span
                  title={showBilling === true && node.expires ? stamp(node.expires) : undefined}
                  className={`text-(length:--text-xs) text-balance tabular-nums ${
                    remaining != null && remaining <= 0
                      ? 'text-(--status-negative-text)'
                      : remaining != null && remaining <= 7 * 86400000
                        ? 'text-(--status-warning-text)'
                        : 'text-text-secondary'
                  }`}
                >
                  {showBilling === 'pending' ? '待同步' : renew(node.expires, now)}
                </span>
              );
            },
          },
        ] satisfies DataColumn<PublicStatusTableRow>[])
      : []),
  ];

  return (
    <DataTable
      compact
      caption="公开节点状态表"
      loading={loading}
      rows={rows}
      columns={columns}
      rowKey="id"
      stickyFirstColumn
      onRowClick={link ? (row) => openNode(publicNodePath(row.id)) : undefined}
      toolbarStart={
        toolbarStart || (
          <span className="text-(length:--text-sm) font-medium tabular-nums">
            {nodes.length} 台节点
          </span>
        )
      }
      columnControls={{
        storageKey: 'viorka.columns.public-status',
        alwaysVisible: ['alias', 'onlineSort'],
        label: '选择列',
      }}
    />
  );
}
