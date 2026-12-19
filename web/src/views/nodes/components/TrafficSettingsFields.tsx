import { Network } from 'lucide-react';
import { type ReactNode, useId } from 'react';
import type { TelemetryFast } from '@/api/telemetry';
import {
  billableTraffic,
  defaultTrafficSettings,
  gbToBytes,
  isTrafficSettings,
  type TrafficSettings,
} from '@/api/traffic';
import { Button } from '@/components/arc/button/button';
import { Input } from '@/components/arc/input/input';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import { UsageMeter } from '@/components/arc/usage-meter/usage-meter';
import { TimeField, TimeZoneField } from '@/components/date-time-fields';
import { byteAmount, bytesToGbInput, formatBytes } from '@/utils/byte-units';
import { invalidTimeZoneMessage, isTimeZone } from '@/utils/time-zone';

export type TrafficValues = {
  interfaces: string;
  day: string;
  time: string;
  timezone: string;
  quota: string;
  billing: TrafficSettings['billing_mode'];
};

export function trafficValues(settings = defaultTrafficSettings): TrafficValues {
  return {
    interfaces: settings.interfaces,
    day: String(settings.reset_day),
    time: `${String(settings.reset_hour).padStart(2, '0')}:${String(settings.reset_minute).padStart(2, '0')}`,
    timezone: settings.timezone,
    quota: bytesToGbInput(settings.quota_bytes),
    billing: settings.billing_mode,
  };
}

export function trafficSettings(
  values: TrafficValues,
  previous?: TrafficSettings,
): TrafficSettings {
  const [hour, minute] = values.time.split(':').map(Number);
  const next: TrafficSettings = {
    interfaces: [
      ...new Set(
        values.interfaces
          .split(',')
          .map((n) => n.trim())
          .filter(Boolean),
      ),
    ]
      .sort()
      .join(','),
    reset_day: Number(values.day),
    reset_hour: hour,
    reset_minute: minute,
    timezone: values.timezone.trim(),
    billing_mode: values.billing,
    quota_bytes:
      previous && values.quota === trafficValues(previous).quota
        ? previous.quota_bytes
        : gbToBytes(values.quota),
  };
  if (!/^\d+$/.test(values.day) || !/^\d{2}:\d{2}$/.test(values.time) || !isTrafficSettings(next)) {
    if (!isTimeZone(next.timezone)) throw new Error(invalidTimeZoneMessage);
    throw new Error('请核对网卡名称、每月 1 到 31 日的重置日期和时间。');
  }
  return next;
}

const billingOptions = [
  { value: 'both', label: '双向（RX + TX）' },
  { value: 'outbound', label: '仅上行（TX）' },
  { value: 'inbound', label: '仅下行（RX）' },
];

export default function TrafficSettingsFields({
  values,
  onChange,
  traffic,
  disabled = false,
  calibrationSlot,
}: {
  values: TrafficValues;
  onChange: (v: TrafficValues) => void;
  traffic?: TelemetryFast['traffic'];
  disabled?: boolean;
  calibrationSlot?: ReactNode;
}) {
  const interfacesHintId = useId();
  const set = (key: keyof TrafficValues, value: string) => onChange({ ...values, [key]: value });

  const used = billableTraffic(traffic?.rx_bytes, traffic?.tx_bytes, values.billing);
  let quota: string | undefined;
  try {
    quota = gbToBytes(values.quota);
  } catch {
    // A draft can be incomplete while the user types.
  }
  const segments = [
    ...(values.billing !== 'outbound' && traffic?.rx_bytes !== undefined
      ? [{ id: 'rx', label: '接收（RX）', value: Number(traffic.rx_bytes) }]
      : []),
    ...(values.billing !== 'inbound' && traffic?.tx_bytes !== undefined
      ? [{ id: 'tx', label: '发送（TX）', value: Number(traffic.tx_bytes) }]
      : []),
  ];

  return (
    <div className="min-w-0 space-y-6">
      {/* 1. Live Usage Preview + Manual Calibration Action */}
      <section aria-labelledby="traffic-usage-heading" className="space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2
            id="traffic-usage-heading"
            className="text-(length:--text-base) font-medium text-foreground"
          >
            本周期用量预览
          </h2>
          {calibrationSlot}
        </div>

        <div className="space-y-3 rounded-(--radius-surface) border-[1px] border-border bg-surface p-4 sm:px-5">
          {used !== undefined && quota !== undefined ? (
            <UsageMeter
              label="用量预览"
              segments={segments}
              limit={quota === '0' ? undefined : Number(quota)}
              formatAmount={byteAmount}
              freeLabel="剩余额度"
              overLabel="超出额度"
            />
          ) : (
            <div className="space-y-1.5">
              <div className="text-(length:--text-sm) font-medium text-foreground">用量预览</div>
              <p className="text-(length:--text-sm) text-text-secondary tabular-nums">
                {formatBytes(used?.toString())}
                {' / '}
                {quota !== undefined
                  ? quota === '0'
                    ? '无限额度'
                    : formatBytes(quota)
                  : '额度待填写'}
              </p>
              {used === undefined && (
                <p className="text-(length:--text-xs) text-text-secondary">等待有效流量数据</p>
              )}
            </div>
          )}
          <p className="text-(length:--text-xs) text-text-secondary">
            按当前计费方向与额度实时预览，网卡和账期变更需保存并由节点应用后生效。
          </p>
        </div>
      </section>

      {/* 2. Billing Direction, Quota & Interfaces */}
      <fieldset disabled={disabled} className="min-w-0 space-y-6">
        <section aria-labelledby="traffic-policy-heading" className="space-y-3">
          <h2
            id="traffic-policy-heading"
            className="text-(length:--text-base) font-medium text-foreground"
          >
            计费规则与统计网卡
          </h2>

          <div className="divide-y-[1px] divide-border rounded-(--radius-surface) border-[1px] border-border bg-surface">
            <div className="flex flex-wrap items-center justify-between gap-4 p-4 sm:px-5">
              <div className="min-w-0 space-y-0.5">
                <div className="text-(length:--text-sm) font-medium text-foreground">
                  流量计费方式
                </div>
                <p className="text-(length:--text-xs) text-text-secondary">
                  决定计入周期额度的流量方向。
                </p>
              </div>
              <div className="max-w-full overflow-x-auto">
                <SegmentedControl
                  label="流量计费方式"
                  options={billingOptions}
                  value={values.billing}
                  onValueChange={(value) => {
                    if (!disabled) set('billing', value);
                  }}
                />
              </div>
            </div>

            <div className="grid min-w-0 items-start gap-4 p-4 md:grid-cols-2 sm:px-5">
              <Input
                label="每周期流量额度（GB）"
                inputMode="decimal"
                value={values.quota}
                onChange={(e) => set('quota', e.target.value)}
                description="1 GB = 1024 MB。0 表示无限额度，额度仅用于用量提示，不限制流量。"
              />
              <div className="grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-end gap-2">
                <Input
                  label="统计网卡"
                  value={values.interfaces}
                  onChange={(e) => set('interfaces', e.target.value)}
                  placeholder="eth0,eth1"
                  aria-describedby={interfacesHintId}
                />
                <Button
                  type="button"
                  variant="secondary"
                  disabled={disabled || !values.interfaces}
                  onClick={() => set('interfaces', '')}
                >
                  <Network size={16} aria-hidden="true" />
                  使用默认网卡
                </Button>
                <p
                  id={interfacesHintId}
                  className="col-span-2 text-(length:--text-xs) text-text-secondary"
                >
                  多个网卡以逗号分隔，留空使用默认过滤规则。
                </p>
              </div>
            </div>
          </div>
        </section>

        {/* 3. Billing Reset Cycle */}
        <section aria-labelledby="traffic-cycle-heading" className="space-y-3">
          <h2
            id="traffic-cycle-heading"
            className="text-(length:--text-base) font-medium text-foreground"
          >
            账期重置周期
          </h2>

          <div className="@container space-y-4 rounded-(--radius-surface) border-[1px] border-border bg-surface p-4 sm:px-5">
            <div className="grid min-w-0 items-start gap-4 @md:grid-cols-2 @xl:grid-cols-[1fr_1fr_minmax(14rem,1fr)]">
              <Input
                label="每月重置日期"
                type="number"
                min={1}
                max={31}
                step={1}
                value={values.day}
                onChange={(e) => set('day', e.target.value)}
                description="1 到 31 日，月份天数不足时取末日。"
              />
              <TimeField
                label="重置时间"
                disabled={disabled}
                value={values.time}
                onChange={(time) => set('time', time)}
              />
              <TimeZoneField
                label="计费时区"
                className="@md:col-span-2 @xl:col-span-1"
                disabled={disabled}
                value={values.timezone}
                onChange={(timezone) => set('timezone', timezone)}
              />
            </div>

            <div className="wrap-anywhere border-t-[1px] border-border pt-3 text-(length:--text-xs) text-text-secondary tabular-nums">
              生效规则：每月 {values.day || '--'} 日 {values.time || '--:--'}（
              {values.timezone.trim() || '未填时区'}）重置周期流量统计。
            </div>
          </div>
        </section>
      </fieldset>
    </div>
  );
}
