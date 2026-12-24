import {
  ArrowDown,
  ArrowUp,
  CalendarDays,
  CircleDollarSign,
  Cpu,
  Database,
  Gauge,
  Globe,
  HardDrive,
  type LucideIcon,
  MemoryStick,
  RefreshCw,
} from 'lucide-react';
import { createContext, memo, useContext } from 'react';
import type { ProbeLine, StatusNode } from '@/api/public-status';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/arc/popover/popover';
import { CountryFlag } from '@/components/country-flag';
import { NodeClockSkew } from '@/components/node-clock-skew';
import { NodeOSIcon } from '@/components/node-os-icon';
import { TCPProbeRow } from '@/components/tcp-probe-row';
import { MB } from '@/utils/byte-units';
import { rentalPrice } from '@/utils/node-assets';
import { interpolatedUsageColor } from '@/utils/usage-tone';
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
  statusSampleTimes,
} from '../format';
import { statusProbePeriod, statusProbeSlots } from '../probe-slots';
import { nodeCard, resourceGrid, trafficGrid } from './overview-layout';
import PublicDailyTraffic from './PublicDailyTraffic';
import PublicNodeLink from './PublicNodeLink';

const segmentCount = 18;
const trafficColors = Array.from({ length: segmentCount }, (_, index) =>
  interpolatedUsageColor((100 * index) / (segmentCount - 1)),
);

function activeSegments(ratio: number | null) {
  return Math.ceil((Math.min(100, Math.max(0, ratio ?? 0)) * segmentCount) / 100);
}

const Segments = memo(function Segments({
  active,
  color,
}: {
  active: number;
  color: string | readonly string[];
}) {
  return (
    <div aria-hidden className="flex h-2 gap-0.5">
      {Array.from({ length: segmentCount }, (_, i) => (
        <span
          // biome-ignore lint/suspicious/noArrayIndexKey: Each mark represents a fixed position on the scale.
          key={i}
          className="min-w-0 flex-1 bg-border"
          style={
            i < active
              ? { backgroundColor: typeof color === 'string' ? color : color[i] }
              : undefined
          }
        />
      ))}
    </div>
  );
});

export const TrafficSource = createContext<'实时' | '快照'>('实时');

function TrafficSourceLabel() {
  return useContext(TrafficSource);
}

const Traffic = memo(function Traffic({
  speeds,
  lifetime,
  direction,
  rate,
}: {
  speeds: StatusNode['speeds'];
  lifetime: StatusNode['lifetime'];
  direction: 'rx' | 'tx';
  rate: number | null | undefined;
}) {
  const up = direction === 'tx',
    Icon = up ? ArrowUp : ArrowDown;
  const [value, unit] = speed(rate).split(' ');
  const samples = speeds.slice(-20);
  const peak = Math.max(1, ...samples.map((p) => p[direction] ?? 0));
  return (
    <div className="row-span-3 grid min-w-0 grid-cols-1 grid-rows-subgrid gap-y-2">
      <div className="flex flex-wrap items-center justify-between gap-1">
        <span className="inline-flex shrink-0 items-center gap-1.5 text-text-secondary">
          <Icon size={14} aria-hidden />
          {up ? '上行' : '下行'}
        </span>
        <strong
          className={`ml-auto whitespace-nowrap text-(length:--text-xl) font-medium leading-none ${rate == null ? 'text-text-secondary' : rate >= MB ? 'text-(--status-warning-text)' : 'text-(--status-positive-text)'}`}
        >
          {value}
          <small className="ml-0.5 text-(length:--text-xs) font-normal text-text-secondary">
            {unit}
          </small>
        </strong>
      </div>
      <div className="flex items-center gap-2">
        <div className="flex h-2.5 min-w-0 flex-1 items-center justify-between gap-0.5" aria-hidden>
          {samples.map((p) => {
            const v = p[direction];
            return (
              <span
                key={p.at}
                className={`size-1 min-w-0 rounded-full ${v ? 'bg-success' : 'bg-border'}`}
                style={{ transform: `scale(${v ? 0.7 + v / peak : 0.5})` }}
              />
            );
          })}
        </div>
        <span className="shrink-0 text-text-secondary">
          {rate == null ? '无读数' : <TrafficSourceLabel />}
        </span>
      </div>
      <div className="flex flex-wrap items-center justify-between gap-1 text-text-secondary">
        <span className="inline-flex shrink-0 items-center gap-1">
          <Globe size={14} aria-hidden />
          {up ? '出站' : '入站'}
        </span>
        <span
          className="ml-auto whitespace-nowrap"
          title={
            lifetime
              ? `自 ${stamp(lifetime.start)} 起${lifetime.partial ? '，记录不完整' : ''}`
              : undefined
          }
        >
          {bytes(lifetime?.[direction])}
        </span>
      </div>
    </div>
  );
});
const Reading = memo(function Reading({
  name,
  icon: Icon,
  color,
  reading,
  detail,
  ratio,
}: {
  name: string;
  icon: LucideIcon;
  color: string;
  reading: string;
  detail: string;
  ratio: number | null;
}) {
  return (
    <div className="min-w-0">
      <div className="flex justify-between gap-1">
        <span className="inline-flex items-center gap-1.5 text-(length:--text-xs) text-text-secondary">
          <Icon size={14} aria-hidden />
          {name}
        </span>
        <strong className="font-medium">{reading}</strong>
      </div>
      <div className="my-1 break-words text-(length:--text-xs) text-text-secondary">{detail}</div>
      <Segments active={activeSegments(ratio)} color={color} />
    </div>
  );
});

const Quality = memo(function Quality({ line, now }: { line: ProbeLine; now: number }) {
  const slots = statusProbeSlots(line, now);
  const losses = slots.flatMap(({ point }) => (point ? [point.loss] : []));
  const averageLoss = losses.length
    ? losses.reduce((sum, loss) => sum + loss, 0) / losses.length
    : undefined;
  return (
    <TCPProbeRow
      name={line.name}
      ping={line.latest?.ping}
      loss={averageLoss}
      slots={slots}
      period={statusProbePeriod}
      loaded
    />
  );
});

function completedProbeWindow(snapshotAt: string) {
  const period = statusProbePeriod * 1000;
  return Math.floor(Date.parse(snapshotAt) / period) * period;
}

type PublicNodeCardProps = {
  node: StatusNode;
  now: number;
  snapshotAt: string;
  link?: boolean;
  showBilling?: boolean | 'pending';
  deferredHeight?: number;
};

function samePublicNodeCard(prev: PublicNodeCardProps, next: PublicNodeCardProps): boolean {
  if (prev.node !== next.node || prev.deferredHeight !== next.deferredHeight) return false;
  if (prev.showBilling !== next.showBilling || prev.link !== next.link) return false;
  if (prev.now === next.now && prev.snapshotAt === next.snapshotAt) return true;
  const prevStale = Boolean(prev.node.fast && Date.parse(prev.node.fast.expires_at) <= prev.now);
  const nextStale = Boolean(next.node.fast && Date.parse(next.node.fast.expires_at) <= next.now);
  if (
    prevStale !== nextStale ||
    statusFullFresh(prev.node, prev.now) !== statusFullFresh(next.node, next.now)
  )
    return false;
  if (periodUsage(prev.node.fast, prev.now) !== periodUsage(next.node.fast, next.now)) return false;
  if (renew(prev.node.expires, prev.now) !== renew(next.node.expires, next.now)) return false;
  if (next.node.lines.length > 0 && prev.snapshotAt !== next.snapshotAt) {
    return completedProbeWindow(prev.snapshotAt) === completedProbeWindow(next.snapshotAt);
  }
  return true;
}

const NodeCard = memo(function NodeCard({
  node: n,
  showBilling = true,
  now,
  snapshotAt,
  link = true,
  deferredHeight,
}: PublicNodeCardProps) {
  return (
    <article
      data-node-id={n.id}
      aria-busy={deferredHeight ? true : undefined}
      style={deferredHeight ? { height: deferredHeight } : undefined}
      className={`status-node-card ${nodeCard} ${n.online ? 'bg-surface border-border' : 'bg-(--danger-muted) border-danger'}`}
    >
      <header className="grid grid-cols-[minmax(0,1fr)_auto] items-start gap-3">
        <div className="min-w-0">
          <h2
            className={`relative flex items-start gap-2 text-base font-medium ${n.online ? '' : 'text-(--status-negative-text)'}`}
          >
            <CountryFlag code={n.country} standalone className="mt-1" />
            {link ? (
              <PublicNodeLink
                className="min-w-0 wrap-anywhere hover:text-accent after:absolute after:-inset-y-2.5 after:inset-x-0"
                node={n}
              />
            ) : (
              <span className="min-w-0 wrap-anywhere">{n.alias}</span>
            )}
          </h2>
          {!deferredHeight && (n.group || n.ipv4 || n.ipv6 || !n.online) && (
            <div className="mt-2 flex flex-wrap items-center gap-1.5">
              {n.group && (
                <Badge className="max-w-full whitespace-normal! leading-normal!" title={n.group}>
                  {n.group}
                </Badge>
              )}
              {[n.ipv4 ? 'V4' : '', n.ipv6 ? 'V6' : ''].filter(Boolean).map((label) => (
                <Badge
                  key={label}
                  tone="success"
                  outline
                  size="sm"
                  title={n.ip_at ? stamp(n.ip_at) : undefined}
                >
                  {label}
                </Badge>
              ))}
              {!n.online && <Badge tone="danger">离线</Badge>}
            </div>
          )}
        </div>
        {!deferredHeight && (
          <Popover>
            <PopoverTrigger asChild>
              <Button
                variant="ghost"
                aria-label={`节点信息，${n.os || '系统未知'}，采样与账期`}
                title={n.os || '采样与账期'}
                className="size-(--control-height-md)! min-w-0! p-0!"
              >
                <NodeOSIcon os={n.os} />
              </Button>
            </PopoverTrigger>
            <PopoverContent>
              <p className="wrap-anywhere">{n.os || '系统未知'}</p>
              {n.online && <NodeClockSkew seconds={n.clock_skew_seconds} />}
              <dl className="space-y-2 text-(length:--text-sm) tabular-nums">
                {[
                  ...statusSampleTimes(n),
                  ['地址族观测', n.ip_at],
                  ['运行时长采样', n.uptime_at],
                  ['流量账期结束', n.fast?.period_end],
                  ...(showBilling === true ? [['租用到期', n.expires]] : []),
                ].map(([label, date]) => (
                  <div key={label}>
                    <dt className="text-text-secondary">{label}</dt>
                    <dd>{date ? stamp(date) : '未记录'}</dd>
                  </div>
                ))}
              </dl>
            </PopoverContent>
          </Popover>
        )}
      </header>
      {!deferredHeight && (
        <NodeReadings node={n} now={now} snapshotAt={snapshotAt} showBilling={showBilling} />
      )}
    </article>
  );
}, samePublicNodeCard);

function NodeReadings({ node: n, now, snapshotAt, showBilling }: PublicNodeCardProps) {
  const f = n.fast,
    d = n.full;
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
  const usage = periodUsage(f, now),
    quota = f?.quota == null ? null : BigInt(f.quota);
  const usedPercent =
    usage != null && quota
      ? Math.min(100, Math.round((100 * Number(usage)) / Number(quota)))
      : null;
  const level = f?.cpu ?? null;
  const showDays = n.uptime != null && n.uptime >= 86400;
  const age = n.uptime == null ? null : Math.floor(n.uptime / (showDays ? 86400 : 3600));
  const probeWindow = completedProbeWindow(snapshotAt);
  const fresh = statusFastFresh(n, now) ? f : null;
  return (
    <>
      <div className={resourceGrid}>
        <Reading
          icon={Cpu}
          color="var(--metric-cpu)"
          name="CPU"
          reading={percent(level)}
          detail={n.cpu_cores ? `${n.cpu_cores} 核` : '等待 Agent 上报核数'}
          ratio={level}
        />
        <Reading
          icon={MemoryStick}
          color="var(--metric-memory)"
          name="内存"
          reading={percent(ram)}
          detail={`${bytes(f?.ram_used)} / ${bytes(f?.ram_total)}`}
          ratio={ram}
        />
        <Reading
          icon={HardDrive}
          color="var(--metric-disk)"
          name="磁盘"
          reading={percent(disk)}
          detail={`${bytes(d?.disk_used)} / ${bytes(d?.disk_total)}`}
          ratio={disk}
        />
        <Reading
          icon={Gauge}
          color="var(--metric-load_one)"
          name="负载"
          reading={fixed(d?.load1)}
          detail={`${fixed(d?.load1)} / ${fixed(d?.load5)} / ${fixed(d?.load15)}`}
          ratio={n.cpu_cores && d?.load1 != null ? (100 * d.load1) / n.cpu_cores : null}
        />
      </div>

      <div className={trafficGrid}>
        <Traffic speeds={n.speeds} lifetime={n.lifetime} direction="tx" rate={fresh?.tx} />
        <Traffic speeds={n.speeds} lifetime={n.lifetime} direction="rx" rate={fresh?.rx} />
      </div>
      <div className="relative isolate space-y-2 border-t border-border pt-3 text-(length:--text-xs) text-text-secondary">
        <div className="flex flex-wrap items-center justify-between gap-1">
          <span className="inline-flex items-center gap-1.5">
            <Database size={14} />
            剩余流量{' '}
            <strong>
              {quota === 0n
                ? ''
                : quota != null && usage != null
                  ? bytes(quota > usage ? quota - usage : 0n)
                  : '—'}
            </strong>
            <PublicDailyTraffic node={n} remainingStrip />
          </span>
          <span className="tabular-nums">
            {usage !== null && !!f?.traffic_quality?.length && (
              <span className="text-(--status-warning-text)">统计不完整 </span>
            )}
            {bytes(usage)} / {quota === 0n ? '♾️' : bytes(quota)}
          </span>
        </div>
        <Segments active={activeSegments(usedPercent)} color={trafficColors} />
      </div>
      {!!n.lines.length && (
        <section className="space-y-2 border-t border-border py-3">
          <h3 className="sr-only">线路质量</h3>

          <ul className="grid gap-1">
            {n.lines.map((line) => (
              <Quality key={line.slot} line={line} now={probeWindow} />
            ))}
          </ul>
        </section>
      )}
      <footer className="mt-auto space-y-3 text-(length:--text-xs) font-medium text-text-secondary">
        <dl className="grid grid-cols-2 gap-3 sm:gap-5">
          <div className="flex flex-wrap items-center justify-between gap-1">
            <dt className="inline-flex items-center gap-2">
              <RefreshCw size={13} aria-hidden />
              {n.online ? '在线' : '运行'}
            </dt>
            <dd className="ml-auto" title={n.uptime_at ? stamp(n.uptime_at) : undefined}>
              <span className="sr-only">系统运行时长</span>
              {age == null ? (
                '未知'
              ) : (
                <>
                  <strong className="text-base font-medium text-(--status-information-text)">
                    {age}
                  </strong>
                  <span className="ml-0.5">{showDays ? '天' : '小时'}</span>
                </>
              )}
            </dd>
          </div>
          {showBilling && (
            <div className="flex flex-wrap items-center justify-between gap-1">
              <dt className="inline-flex items-center gap-2">
                <CalendarDays size={13} aria-hidden />
                到期
              </dt>
              <dd
                className="ml-auto"
                title={showBilling === true && n.expires ? stamp(n.expires) : undefined}
              >
                {showBilling === 'pending' ? (
                  '—'
                ) : n.expires ? (
                  renew(n.expires, now)
                ) : (
                  <>
                    <span aria-hidden className="text-base">
                      ♾️
                    </span>
                    <span className="sr-only">永不过期</span>
                  </>
                )}
              </dd>
            </div>
          )}
        </dl>
        <div className="flex flex-wrap items-center gap-1.5">
          {Array.from(new Set(n.tags.filter(Boolean))).map((label) => (
            <Badge key={label} className="max-w-full" title={label}>
              <span className="whitespace-normal wrap-anywhere">{label}</span>
            </Badge>
          ))}
          {showBilling === 'pending' ? (
            <Badge outline icon={<CircleDollarSign aria-hidden />}>
              —
            </Badge>
          ) : (
            showBilling && (
              <Badge
                tone="success"
                outline
                icon={<CircleDollarSign aria-hidden />}
                className="max-w-full"
              >
                <span className="whitespace-normal wrap-anywhere">{rentalPrice(n)}</span>
              </Badge>
            )
          )}
        </div>
      </footer>
    </>
  );
}

export default NodeCard;
