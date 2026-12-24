import { ArrowLeft } from 'lucide-react';
import { useEffect, useEffectEvent, useId, useLayoutEffect, useRef, useState } from 'react';
import { ApiError } from '@/api/client';
import type { MemberTraffic, ReadMemberTraffic, TrafficKind } from '@/api/member-traffic';
import { Button } from '@/components/arc/button/button';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import EmptyStates from '@/components/empty-states';
import InitialSkeleton from '@/components/initial-skeleton';
import { RefreshButton } from '@/components/refresh-button';
import CalendarNavigation from './CalendarNavigation';
import { calendarOf, changeTimezone, type TrafficView, trafficQuery } from './history';
import TrafficChart from './TrafficChart';

const kinds = [
  { value: 'subscription', label: '订阅额度' },
  { value: 'relay', label: '独享中转' },
];
const zones = [
  { value: 'UTC', label: 'UTC' },
  { value: 'Asia/Shanghai', label: '北京时间' },
];
const ranges = [
  { value: '7d', label: '近 7 天' },
  { value: '30d', label: '近 30 天' },
  { value: 'month', label: '按月' },
];

interface Props {
  initialKind: TrafficKind;
  read: ReadMemberTraffic;
  onAccessLost: () => void;
}

interface Result {
  read: ReadMemberTraffic;
  view: TrafficView;
  data: MemberTraffic;
}

export default function TrafficHistory({ initialKind, read, onAccessLost }: Props) {
  // A refresh is a new request for the same view, so its last successful result stays visible.
  const [request, setRequest] = useState<{ view: TrafficView }>({
    view: { kind: initialKind, tz: 'UTC', range: '7d' },
  });
  const { view } = request;
  const [selectedDay, selectDay] = useState<string>();
  const [result, setResult] = useState<Result>();
  const [loading, setLoading] = useState(true);
  const { toast, dismiss } = useToastStack();
  const notice = useId();
  const close = useEffectEvent(onAccessLost);
  const previous = result?.read === read ? result : undefined;
  const history = previous?.view === view ? previous.data : undefined;
  const calendar = previous && calendarOf(previous.data, view.tz);
  const showKinds =
    initialKind === 'relay' ||
    view.kind === 'relay' ||
    previous?.data.available_kinds.includes('relay');
  const month = view.month ?? calendar?.last.slice(0, 7);

  const hourly = Boolean(view.hourDate);
  const wasHourly = useRef(false);
  const switchButton = useRef<HTMLButtonElement>(null);
  useLayoutEffect(() => {
    // The button that opened a different granularity has left the DOM.
    if (hourly === wasHourly.current || (!hourly && !history)) return;
    switchButton.current?.focus();
    wasHourly.current = hourly;
  }, [hourly, history]);

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    setLoading(true);
    read(trafficQuery(request.view), signal)
      .then((data) => {
        if (!signal.aborted) setResult({ read, view: request.view, data });
      })
      .catch((cause) => {
        if (signal.aborted) return;
        if (
          cause instanceof ApiError &&
          (cause.status === 401 || cause.status === 403 || cause.status === 404)
        ) {
          setResult(undefined);
          close();
          toast({
            type: 'error',
            title: '流量历史已不可用',
            description: '请刷新页面，检查访问权限或订阅链接。',
          });
          return;
        }
        toast({
          id: notice,
          type: 'error',
          title: '未能读取流量历史',
          description:
            cause instanceof ApiError && cause.status === 429
              ? '请求过于频繁，请稍后重试。'
              : '请检查网络后重试。',
          action: { label: '重试', onClick: () => setRequest((current) => ({ ...current })) },
        });
      })
      .finally(() => {
        if (!signal.aborted) setLoading(false);
      });
    return () => {
      controller.abort();
      dismiss(notice);
    };
  }, [read, request, notice, toast, dismiss]);

  function change(next: TrafficView) {
    setLoading(true);
    setRequest({ view: next });
  }

  function refresh() {
    setRequest((current) => ({ ...current }));
  }

  return (
    <div className="group/traffic min-w-0 space-y-2 sm:space-y-3" aria-busy={loading}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        {showKinds ? (
          <SegmentedControl
            variant="solid"
            className="max-sm:[&_button]:px-2!"
            label="流量额度类型"
            options={kinds}
            value={view.kind}
            onValueChange={(kind) => {
              if (kind !== view.kind && (kind === 'subscription' || kind === 'relay'))
                change({ ...view, kind });
            }}
          />
        ) : (
          <span className="text-(length:--text-sm) font-medium">订阅额度</span>
        )}
        <SegmentedControl
          variant="solid"
          className="max-sm:[&_button]:min-w-12! max-sm:[&_button]:px-2!"
          label="流量统计时区"
          options={zones}
          value={view.tz}
          onValueChange={(tz) => {
            if (tz !== view.tz && (tz === 'UTC' || tz === 'Asia/Shanghai'))
              change(changeTimezone(view, tz, previous?.data));
          }}
        />
      </div>
      <div className="flex flex-wrap items-center justify-between gap-2">
        {view.hourDate ? (
          <>
            <Button
              ref={switchButton}
              type="button"
              variant="ghost"
              size="sm"
              onClick={() => change({ ...view, hourDate: undefined })}
            >
              <ArrowLeft size={16} aria-hidden="true" />
              返回按天
            </Button>
            {calendar && (
              <CalendarNavigation
                label="小时明细日期"
                min={calendar.first}
                max={calendar.last}
                today={calendar.last}
                value={view.hourDate}
                onChange={(hourDate) => change({ ...view, hourDate })}
              />
            )}
          </>
        ) : (
          <>
            <SegmentedControl
              variant="solid"
              label="按天查询范围"
              options={ranges}
              value={view.range}
              className="max-[380px]:[&_button]:min-w-12! max-[380px]:[&_button]:px-2!"
              onValueChange={(range) => {
                if (
                  range !== view.range &&
                  (range === '7d' || range === '30d' || range === 'month')
                ) {
                  selectDay(undefined);
                  change({ kind: view.kind, tz: view.tz, range });
                }
              }}
            />
            {view.range === 'month' && calendar && month && (
              <CalendarNavigation
                label="查询月份"
                month
                min={calendar.first.slice(0, 7)}
                max={calendar.last.slice(0, 7)}
                today={calendar.last.slice(0, 7)}
                value={month}
                onChange={(month) => {
                  selectDay(undefined);
                  change({ ...view, month });
                }}
              />
            )}
          </>
        )}
        <RefreshButton label="刷新流量历史" size="sm" loading={loading} onClick={refresh} />
      </div>
      {history ? (
        <TrafficChart
          history={history}
          selectedDay={selectedDay}
          switchButton={switchButton}
          selectDay={selectDay}
          showHours={(date) => {
            selectDay(date);
            change({
              ...view,
              month: view.range === 'month' ? date.slice(0, 7) : undefined,
              hourDate: date,
            });
          }}
        />
      ) : loading ? (
        <InitialSkeleton label="正在读取流量历史" lines={8} />
      ) : (
        <EmptyStates
          variant="unknown"
          headingLevel={3}
          title="流量历史暂不可用"
          action={
            <Button type="button" size="sm" variant="secondary" onClick={refresh}>
              重新加载
            </Button>
          }
        />
      )}
    </div>
  );
}
