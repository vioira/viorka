import { type Ref, useMemo, useRef, useState } from 'react';
import type { MemberTraffic, MemberTrafficItem } from '@/api/member-traffic';
import { Button } from '@/components/arc/button/button';
import { LineChart } from '@/components/arc/line-chart/line-chart';
import EmptyStates from '@/components/empty-states';
import { useMobileViewport } from '@/hooks/use-mobile-viewport';
import { formatBytes } from '@/utils/byte-units';
import CalendarNavigation from './CalendarNavigation';
import { trafficPlot } from './history';

const series = [{ key: 'total', label: '已记录合计', color: 'var(--accent-strong)', area: false }];

function Amount({ label, value }: { label: string; value: string | null }) {
  return (
    <div className="min-w-0 space-y-1">
      <dt className="text-(length:--text-xs) text-text-secondary">{label}</dt>
      <dd
        className="text-(length:--text-sm) font-medium wrap-anywhere tabular-nums"
        title={value === null ? undefined : `${value} B`}
      >
        {formatBytes(value, '无记录')}
      </dd>
    </div>
  );
}

export function PeriodDetails({ item, hourly }: { item: MemberTrafficItem; hourly: boolean }) {
  const known = item.total_bytes !== null;
  const directed = known && (item.upload_bytes !== '0' || item.download_bytes !== '0');
  return (
    <div className="space-y-2" aria-live="polite" aria-atomic="true">
      <div className="flex flex-wrap gap-x-3 gap-y-1 text-(length:--text-xs) text-text-secondary tabular-nums">
        <span className="sr-only">{item.start.slice(0, hourly ? 16 : 10)}</span>
        {item.current && <span>统计中</span>}
        {known && item.has_gap && <span className="text-(--status-warning-text)">部分记录</span>}
        {!hourly && (
          <span>
            有读数 {item.observed_hours}/{item.elapsed_hours + Number(item.current)} 小时
          </span>
        )}
        {!known && <span>{item.current ? '暂未收到有效读数' : '该时段无记录，未计入合计。'}</span>}
      </div>
      {known && (
        <dl className="grid grid-cols-2 gap-2 sm:grid-cols-4">
          <Amount label={hourly ? '小时合计' : '当日合计'} value={item.total_bytes} />
          {directed && (
            <>
              <Amount label="已知上传" value={item.upload_bytes} />
              <Amount label="已知下载" value={item.download_bytes} />
              {item.undirected_bytes !== '0' && (
                <Amount label="未区分方向" value={item.undirected_bytes} />
              )}
            </>
          )}
        </dl>
      )}
      {item.has_estimate && (
        <p className="text-(length:--text-xs) text-text-secondary">
          跨小时估算 {formatBytes(item.estimated_bytes)}，按采样区间分配。
        </p>
      )}
      {item.delayed_bytes && item.delayed_bytes !== '0' && (
        <p className="text-(length:--text-xs) text-(--status-warning-text)">
          含补记 {formatBytes(item.delayed_bytes)}，实际发生时间不确定。
        </p>
      )}
    </div>
  );
}

interface Props {
  history: MemberTraffic;
  selectedDay?: string;
  selectDay: (date: string) => void;
  showHours: (date: string) => void;
  switchButton: Ref<HTMLButtonElement>;
}

export default function TrafficChart({
  history,
  selectedDay,
  selectDay,
  showHours,
  switchButton,
}: Props) {
  const hourly = history.granularity === 'hour';
  const mobile = useMobileViewport();
  const { points, formatTick } = useMemo(() => trafficPlot(history), [history]);
  const { items } = history;
  const [selectedHour, setSelectedHour] = useState<string>();
  const first = items[0];
  const last = items[items.length - 1];
  const selected =
    items.find((item) =>
      hourly ? item.start === selectedHour : item.start.slice(0, 10) === selectedDay,
    ) ?? last;
  const day = selected.start.slice(0, 10);
  const plot = useRef<HTMLDivElement>(null);
  const hold = useRef(false);
  return (
    <>
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 border-t border-border pt-2 tabular-nums sm:pt-3">
        <div className="flex items-baseline gap-2">
          <span className="text-(length:--text-xs) text-text-secondary">已记录合计</span>
          <strong
            className="text-(length:--text-lg) font-medium wrap-anywhere"
            title={history.total_bytes === null ? undefined : `${history.total_bytes} B`}
          >
            {formatBytes(history.total_bytes, '无记录')}
          </strong>
        </div>
        <span className="text-(length:--text-xs) text-text-secondary">
          {hourly
            ? `${first.start.slice(11, 13)} 时至 ${last.start.slice(11, 13)} 时`
            : `${first.start.slice(0, 10)} 至 ${last.start.slice(0, 10)}`}
        </span>
      </div>
      {history.delayed_bytes && history.delayed_bytes !== '0' && (
        <p className="text-(length:--text-xs) text-(--status-warning-text)">
          区间含补记 {formatBytes(history.delayed_bytes)}，
          {hourly ? '补记时段的用量不代表实时峰值。' : '按收到读数或结算时间计入。'}
        </p>
      )}
      {history.total_bytes === null ? (
        <EmptyStates
          compact
          headingLevel={3}
          title="该时段暂无流量记录"
          description="未收到有效读数的时段不会按零流量计算。"
        />
      ) : (
        <div
          ref={plot}
          onPointerMoveCapture={(event) => {
            // Keep a clicked point selected while moving to the details button.
            if (hold.current && event.pointerType === 'mouse' && !event.buttons)
              event.stopPropagation();
          }}
          onPointerLeave={() => {
            hold.current = false;
          }}
          onPointerDownCapture={(event) => {
            hold.current = event.pointerType === 'mouse';
          }}
        >
          <LineChart
            label={hourly ? '每小时流量' : '每日流量'}
            categoryLabel={hourly ? '小时' : '日期'}
            className="rounded-(--radius-control) bg-surface p-2 group-has-[[aria-expanded=true]]/traffic:pointer-events-none"
            series={series}
            data={points}
            minYSpan={4}
            formatTick={formatTick}
            height={mobile ? 140 : 180}
            curve="linear"
            onActiveChange={(at) => {
              if (at === null || !items[at]) return;
              if (hourly) setSelectedHour(items[at].start);
              else selectDay(items[at].start.slice(0, 10));
            }}
          />
        </div>
      )}
      <section
        aria-label={hourly ? '小时流量明细' : '单日流量明细'}
        className="space-y-2 border-t border-border pt-2 sm:pt-3"
        onPointerDownCapture={(event) => {
          // Closing a calendar over the plot must not immediately replace the chosen day on hover.
          if (event.pointerType !== 'mouse' || !plot.current) return;
          hold.current =
            event.target instanceof Element &&
            !!event.target.closest('[data-date]:enabled') &&
            document.elementsFromPoint(event.clientX, event.clientY).includes(plot.current);
        }}
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 className="text-(length:--text-sm) font-medium tabular-nums">
            {hourly ? `${day} ${selected.start.slice(11, 16)}` : '单日明细'}
          </h3>
          {!hourly && (
            <>
              <div className="max-w-full max-sm:order-last max-sm:mx-auto">
                <CalendarNavigation
                  label="单日明细日期"
                  min={first.start.slice(0, 10)}
                  max={last.start.slice(0, 10)}
                  today={history.server_time.slice(0, 10)}
                  value={day}
                  onChange={selectDay}
                />
              </div>
              <Button
                ref={switchButton}
                type="button"
                variant="secondary"
                size="sm"
                onClick={() => showHours(day)}
              >
                查看小时明细
              </Button>
            </>
          )}
        </div>
        <PeriodDetails item={selected} hourly={hourly} />
      </section>
    </>
  );
}
