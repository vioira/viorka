import { ChevronLeft, ChevronRight } from 'lucide-react';
import { useEffect, useEffectEvent, useMemo, useRef, useState } from 'react';
import { ApiError } from '@/api/client';
import {
  type DailyRange,
  type DailyTrafficHistory,
  readDailyTraffic,
  type TrafficCalendar,
} from '@/api/daily-traffic';
import { statusAccessLost } from '@/api/public-status';
import type { DailyTrafficRecord } from '@/api/telemetry';
import { billableTraffic } from '@/api/traffic';
import { Button } from '@/components/arc/button/button';
import { LineChart } from '@/components/arc/line-chart/line-chart';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import { DateField } from '@/components/date-time-fields';
import InitialSkeleton from '@/components/initial-skeleton';
import { RefreshButton } from '@/components/refresh-button';
import { useSharedClock } from '@/hooks/use-clock';
import { useMobileViewport } from '@/hooks/use-mobile-viewport';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import { formatBytes } from '@/utils/byte-units';
import { dateFormatter, shiftMonth, type TrafficDay, trafficDays, trafficPoints } from './days';
import type { TrafficSource } from './index';

const ranges = [
  { value: '7d', label: '近 7 天' },
  { value: '30d', label: '近 30 天' },
  { value: 'month', label: '按月' },
];
const series = [
  { key: 'rx', label: '下行', color: 'var(--traffic-download)', area: false },
  { key: 'tx', label: '上行', color: 'var(--traffic-upload)', area: false, dashed: true },
];
const billing = { both: '双向', inbound: '仅下行', outbound: '仅上行' };
type Query = { range: DailyRange; month?: string };

function Step({
  label,
  next,
  disabled,
  onClick,
}: {
  label: string;
  next?: boolean;
  disabled: boolean;
  onClick: () => void;
}) {
  const Icon = next ? ChevronRight : ChevronLeft;
  return (
    <Button
      type="button"
      variant="ghost"
      size="sm"
      aria-label={label}
      disabled={disabled}
      onClick={onClick}
      className="px-2!"
    >
      <Icon size={16} aria-hidden="true" />
    </Button>
  );
}

function Amount({ label, value, large }: { label: string; value: bigint | null; large?: boolean }) {
  return (
    <div className="min-w-0 space-y-1">
      <dt className="text-(length:--text-xs) text-text-secondary">{label}</dt>
      <dd
        className={`font-medium wrap-anywhere tabular-nums ${large ? 'text-(length:--text-lg)' : 'text-(length:--text-sm)'}`}
        title={value === null ? undefined : `${value} B`}
      >
        {formatBytes(value, '—')}
      </dd>
    </div>
  );
}

function DayDetail({ day, calendar }: { day: TrafficDay; calendar: TrafficCalendar }) {
  const mode = calendar.billing_mode;
  const used = billableTraffic(day.rx?.toString(), day.tx?.toString(), mode);
  const stamp = new Intl.DateTimeFormat('sv-SE', {
    timeZone: calendar.timezone,
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hourCycle: 'h23',
  });
  return (
    <div className="space-y-3" aria-live="polite" aria-atomic="true">
      <dl className="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <Amount label="下行" value={day.rx} />
        <Amount label="上行" value={day.tx} />
        <Amount label="双向合计" value={day.total} />
        <Amount label={`当前${billing[mode]}计费试算`} value={used ?? null} />
      </dl>
      <div className="min-h-9 space-y-1 text-(length:--text-xs) text-text-secondary tabular-nums">
        {!day.records.length && <p>{day.date} 缺报，未计入合计。</p>}
        {day.records.map((row) => (
          <p className="flex flex-wrap gap-x-4" key={row.day_start}>
            <span>
              统计区间 {stamp.format(Date.parse(row.day_start))} 至{' '}
              <span className="whitespace-nowrap">{stamp.format(Date.parse(row.day_end))}</span>
            </span>
            <span>最后采样 {stamp.format(Date.parse(row.sampled_at))}</span>
          </p>
        ))}
        {day.notes.length > 0 && (
          <p className="text-(--status-warning-text)">{day.notes.join('，')}</p>
        )}
      </div>
    </div>
  );
}

export function TrafficChart({
  history,
  live,
  now,
}: {
  history: DailyTrafficHistory;
  live?: DailyTrafficRecord | null;
  now: number;
}) {
  const { calendar } = history;
  const mobile = useMobileViewport();
  const summary = useMemo(() => trafficDays(history, live, now), [history, live, now]);
  const { days, known, flagged } = summary;
  const points = useMemo(() => trafficPoints(days), [days]);
  const [selected, setSelected] = useState(days.length - 1);
  const index = Math.min(selected, days.length - 1);
  const day = days[index];
  const chart = useRef<HTMLDivElement>(null);
  const holdDay = useRef(false);
  return (
    <>
      <div className="flex flex-wrap justify-between gap-x-3 gap-y-1 text-(length:--text-xs) text-text-secondary tabular-nums">
        <span>
          {calendar.start} 至 {calendar.end}（{calendar.timezone}）
        </span>
        <span>
          有记录 {known}/{days.length} 天{known < days.length && `，缺报 ${days.length - known} 天`}
          {flagged > 0 && `，${flagged} 天有标记`}
        </span>
      </div>
      <dl className="grid grid-cols-3 gap-3 border-t border-border pt-2 max-[380px]:grid-cols-2 max-[380px]:gap-2 max-[380px]:[&>div:first-child]:col-span-2 sm:pt-3">
        <Amount
          label={known < days.length ? '已知双向合计' : '双向合计'}
          value={summary.total}
          large
        />
        <Amount label="下行合计" value={summary.rx} large />
        <Amount label="上行合计" value={summary.tx} large />
      </dl>
      <div
        ref={chart}
        onPointerMoveCapture={(event) => {
          if (holdDay.current && event.pointerType === 'mouse') event.stopPropagation();
        }}
        onPointerLeave={() => {
          holdDay.current = false;
        }}
        onPointerDownCapture={() => {
          holdDay.current = false;
        }}
      >
        <LineChart
          className="rounded-(--radius-control) bg-surface p-2 group-has-[[aria-expanded=true]]/traffic:pointer-events-none"
          data={known ? points : []}
          label="每日上下行流量"
          series={series}
          categoryLabel="日期"
          formatTick={(value) => formatBytes(value)}
          height={mobile ? 140 : 190}
          curve="linear"
          emptyLabel="该时段暂无日流量记录"
          onActiveChange={(at) => {
            if (at !== null) setSelected(at);
          }}
        />
      </div>
      <section
        aria-label="单日流量明细"
        className="space-y-2 border-t border-border pt-2 sm:space-y-3 sm:pt-3"
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-14 flex-1 flex-wrap items-baseline gap-x-2">
            <h3 className="font-medium">单日明细</h3>
            {day.date === calendar.today && (
              <span className="text-(length:--text-xs) text-text-secondary">今天</span>
            )}
          </div>
          <div
            className="flex max-w-full items-center gap-1 max-[380px]:w-full max-[380px]:justify-center"
            onPointerDownCapture={(event) => {
              // A click in the calendar portal can expose the plot beneath the pointer.
              // Ignore incidental hover until the mouse exits or presses the chart.
              if (event.pointerType !== 'mouse' || !chart.current) return;
              holdDay.current =
                event.target instanceof Element &&
                !!event.target.closest('[data-date]:enabled') &&
                document.elementsFromPoint(event.clientX, event.clientY).includes(chart.current);
            }}
          >
            <Step label="前一天" disabled={index === 0} onClick={() => setSelected(index - 1)} />
            <DateField
              className="w-44"
              label="单日明细日期"
              hideLabel
              clearable={false}
              format={{ year: 'numeric', month: '2-digit', day: '2-digit' }}
              min={calendar.start}
              max={calendar.end}
              today={calendar.today}
              value={day.date}
              onChange={(value) => {
                const at = days.findIndex((item) => item.date === value);
                if (at >= 0) setSelected(at);
              }}
            />
            <Step
              label="后一天"
              next
              disabled={index === days.length - 1}
              onClick={() => setSelected(index + 1)}
            />
          </div>
        </div>
        <DayDetail day={day} calendar={calendar} />
      </section>
    </>
  );
}

export default function TrafficHistory(props: TrafficSource & { onAccessLost: () => void }) {
  const { nodeId, scope, live } = props;
  const [query, setQuery] = useState<Query>({ range: '7d' });
  const [result, setResult] = useState<{ query: Query; history: DailyTrafficHistory }>();
  const [loading, setLoading] = useState(true);
  const [, report] = useToastFeedback('error', 'node-daily-traffic');
  const close = useEffectEvent(props.onAccessLost);
  const now = useSharedClock(60_000);
  const { range, month } = query;
  // Keep the node's calendar bounds while switching ranges, never the wrong range's totals.
  const calendar = result?.history.calendar;
  const history =
    result?.query.range === range && result.query.month === month ? result.history : undefined;
  const earliest = calendar?.earliest.slice(0, 7);
  const latest = calendar?.today.slice(0, 7);
  const monthValue = month ?? latest;
  const available =
    props.scope === 'public' && props.days < 30 ? ranges.filter((r) => r.value !== '30d') : ranges;

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    setLoading(true);
    readDailyTraffic(nodeId, scope, query.range, query.month, signal)
      .then((history) => {
        if (signal.aborted) return;
        setResult({ query, history });
        report('');
      })
      .catch((cause) => {
        if (signal.aborted) return;
        if (
          statusAccessLost(cause) ||
          (scope === 'public' &&
            cause instanceof ApiError &&
            cause.status === 400 &&
            cause.code !== 'daily_traffic_range_too_large')
        ) {
          setResult(undefined);
          close();
          report('每日流量查询权限或范围已变更，请刷新页面。');
          return;
        }
        report(cause instanceof Error ? cause.message : '读取每日流量失败，请刷新重试。');
      })
      .finally(() => {
        if (!signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [nodeId, scope, query, report]);

  const currentDate = useMemo(
    () => calendar && dateFormatter(calendar.timezone).format(now),
    [calendar, now],
  );
  const previousDate = useRef<string | undefined>(undefined);
  useEffect(() => {
    if (!currentDate) return;
    if (previousDate.current && previousDate.current !== currentDate) {
      setQuery((value) => ({ ...value }));
    }
    previousDate.current = currentDate;
  }, [currentDate]);

  function change(next: Query) {
    setLoading(true);
    setQuery(next);
  }
  return (
    <div className="group/traffic min-w-0 space-y-2 sm:space-y-3" aria-busy={loading}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <SegmentedControl
          label="每日流量查询范围"
          className="max-[380px]:[&_button]:min-w-12! max-[380px]:[&_button]:px-2!"
          options={available}
          value={range}
          onValueChange={(value) => {
            if (value !== range && (value === '7d' || value === '30d' || value === 'month'))
              change({ range: value });
          }}
        />
        {range === 'month' && (
          <div className="flex max-w-full items-center gap-1 max-sm:order-last max-sm:w-full max-sm:justify-center">
            <Step
              label="上个月"
              disabled={!monthValue || !earliest || monthValue <= earliest}
              onClick={() => monthValue && change({ range, month: shiftMonth(monthValue, -1) })}
            />
            <DateField
              className="w-44"
              precision="month"
              label="查询月份"
              hideLabel
              clearable={false}
              min={earliest}
              max={latest}
              value={monthValue ?? ''}
              disabled={!calendar}
              onChange={(value) => {
                if (
                  value !== monthValue &&
                  earliest &&
                  latest &&
                  value >= earliest &&
                  value <= latest
                )
                  change({ range, month: value });
              }}
            />
            <Step
              label="下个月"
              next
              disabled={!monthValue || !latest || monthValue >= latest}
              onClick={() => monthValue && change({ range, month: shiftMonth(monthValue, 1) })}
            />
          </div>
        )}
        <RefreshButton
          label="刷新每日流量"
          size="sm"
          loading={loading}
          onClick={() => setQuery({ ...query })}
        />
      </div>
      {history ? (
        <TrafficChart
          key={history.calendar.start + history.calendar.end}
          history={history}
          live={live}
          now={now}
        />
      ) : (
        <div className="min-h-96">
          {loading ? (
            <InitialSkeleton label="正在读取每日流量" lines={8} />
          ) : (
            <p className="text-(length:--text-sm) text-text-secondary">每日流量未知</p>
          )}
        </div>
      )}
    </div>
  );
}
