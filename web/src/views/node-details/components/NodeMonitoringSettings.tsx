import { Check } from 'lucide-react';
import { type NodeRecord, nodeTime } from '@/api/nodes';
import {
  DEFAULT_LOW_RESOURCE_PROBE_CONCURRENCY,
  DEFAULT_PROBE_CONCURRENCY,
  type TelemetrySettings as Settings,
} from '@/api/telemetry';
import { Input } from '@/components/arc/input/input';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import TCPProbeFields, { type TCPProbeRow } from '@/components/tcp-probe-fields';

export type MonitoringFormValues = {
  probe_method: 'tcp' | 'icmp';
  tcp_global: boolean;
  tcp_targets: TCPProbeRow[];
  collection_seconds: string;
  http_report_seconds: string;
  wss_report_seconds: string;
};

export const timingFields = [
  {
    key: 'collection_seconds',
    label: '常规采集间隔',
    min: 1,
    max: 60,
    unit: '秒',
    description: '1 到 60 秒，默认 30 秒。',
  },
  {
    key: 'http_report_seconds',
    label: 'HTTP 上报间隔',
    min: 30,
    max: 180,
    unit: '秒',
    description: '30 到 180 秒，默认 60 秒。',
  },
  {
    key: 'wss_report_seconds',
    label: 'WSS 实时上报间隔',
    min: 1,
    max: 5,
    unit: '秒',
    description: '1 到 5 秒，默认 2 秒。',
  },
] as const;

const timingPresets = [
  {
    id: 'balanced',
    name: '标准平衡',
    desc: '常规运行推荐',
    collection: 30,
    http: 60,
    wss: 2,
  },
  {
    id: 'realtime',
    name: '实时高频',
    desc: '排查抖动时使用',
    collection: 10,
    http: 30,
    wss: 1,
  },
  {
    id: 'light',
    name: '轻量节流',
    desc: '低配节点省资源',
    collection: 60,
    http: 180,
    wss: 5,
  },
] as const;

export default function NodeMonitoringSettings({
  node,
  values,
  desired,
  admin,
  disabled,
  onChange,
}: {
  node?: NodeRecord | null;
  values: MonitoringFormValues;
  desired?: Settings;
  admin: boolean;
  disabled: boolean;
  onChange: (patch: Partial<MonitoringFormValues>) => void;
}) {
  const activePreset =
    timingPresets.find(
      (preset) =>
        String(preset.collection) === values.collection_seconds &&
        String(preset.http) === values.http_report_seconds &&
        String(preset.wss) === values.wss_report_seconds,
    )?.id ?? 'custom';

  const switchingToGlobal =
    values.tcp_global && desired && !(desired.tcp_probe?.use_global ?? true);
  const connected = node?.state === 'online' && node.engine_capable !== undefined;
  const singleEngine = connected && node.engine_capable && node.engine_profile;
  const telemetry = node?.monitoring?.telemetry;
  const report = connected ? node.monitoring?.telemetry_control?.probe_status : undefined;
  const lastProbe = telemetry?.last_probe;
  const appliedGlobal = telemetry?.settings?.tcp_probe?.use_global;
  const localGlobal = report?.source === 'local' || (!!singleEngine && report?.source !== 'global');
  const inferredLocal =
    singleEngine && (appliedGlobal ?? (desired && (desired.tcp_probe?.use_global ?? true)));
  const policy = report
    ? `${{ local: '本地配置', global: '全局配置', node: '节点独立配置' }[report.source]}，${report.count === 0 ? '没有目标' : `${report.count} 个目标`}`
    : inferredLocal
      ? '本地配置，数量未知'
      : connected && appliedGlobal !== undefined
        ? `${appliedGlobal ? '全局配置' : '节点独立配置'}，数量待确认`
        : '等待 Agent 确认';
  const source = desired?.probe_source ?? desired?.tcp_probe;
  const inheritedTargets = (source?.targets ?? []).map((target, index) => ({
    target: target.replace(/^icmp:/, ''),
    name: source?.names?.[index] ?? '',
  }));

  return (
    <div className="space-y-6">
      {/* 1. Sampling & Reporting Timing */}
      <section aria-labelledby="monitoring-timing-heading" className="space-y-3">
        <div className="flex flex-wrap items-baseline justify-between gap-2">
          <h2
            id="monitoring-timing-heading"
            className="text-(length:--text-base) font-medium text-foreground"
          >
            采集与上报频率
          </h2>
          {activePreset === 'custom' && desired && (
            <span className="text-(length:--text-xs) text-text-secondary">当前为自定义参数</span>
          )}
        </div>

        <div className="divide-y-[1px] divide-border rounded-(--radius-surface) border-[1px] border-border bg-surface">
          {admin && (
            <div className="space-y-2.5 p-4 sm:px-5">
              <div className="text-(length:--text-xs) font-medium text-text-secondary">
                快速预设
              </div>
              <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
                {timingPresets.map((preset) => {
                  const selected = activePreset === preset.id;
                  return (
                    <button
                      key={preset.id}
                      type="button"
                      disabled={disabled}
                      aria-pressed={selected}
                      onClick={() =>
                        onChange({
                          collection_seconds: String(preset.collection),
                          http_report_seconds: String(preset.http),
                          wss_report_seconds: String(preset.wss),
                        })
                      }
                      className={`rounded-(--radius-control) border-[1px] px-3 py-2.5 text-left transition-colors disabled:cursor-not-allowed disabled:opacity-50 ${
                        selected
                          ? 'border-accent bg-(--nav-selected)'
                          : 'border-border bg-surface hover:bg-surface-muted'
                      }`}
                    >
                      <div className="flex items-center justify-between gap-2">
                        <span className="text-(length:--text-sm) font-medium text-foreground">
                          {preset.name}
                        </span>
                        {selected && <Check size={14} className="text-accent" aria-hidden="true" />}
                      </div>
                      <div className="mt-0.5 text-(length:--text-xs) text-text-secondary tabular-nums">
                        {preset.collection}s / {preset.http}s / {preset.wss}s
                      </div>
                      <div className="mt-0.5 text-(length:--text-xs) text-text-secondary">
                        {preset.desc}
                      </div>
                    </button>
                  );
                })}
              </div>
            </div>
          )}

          <fieldset
            disabled={disabled}
            className="grid min-w-0 grid-cols-1 gap-4 p-4 sm:grid-cols-3 sm:px-5"
          >
            {timingFields.map((field) => (
              <Input
                key={field.key}
                label={`${field.label}（${field.unit}）`}
                type="number"
                min={field.min}
                max={field.max}
                step={1}
                required
                value={values[field.key]}
                placeholder="尚未读取"
                description={field.description}
                onChange={(event) => onChange({ [field.key]: event.target.value })}
              />
            ))}
          </fieldset>
        </div>
      </section>

      {/* 2. TCP Probe Targets */}
      <section aria-labelledby="tcp-probe-heading" className="space-y-3">
        <h2
          id="tcp-probe-heading"
          className="text-(length:--text-base) font-medium text-foreground"
        >
          线路延迟探测
        </h2>

        <div className="divide-y-[1px] divide-border rounded-(--radius-surface) border-[1px] border-border bg-surface">
          <dl className="grid gap-3 p-4 text-(length:--text-sm) tabular-nums sm:grid-cols-2 sm:px-5">
            <div>
              <dt className="text-(length:--text-xs) text-text-secondary">当前目标来源</dt>
              <dd className="mt-1 text-foreground">{policy}</dd>
            </div>
            <div>
              <dt className="text-(length:--text-xs) text-text-secondary">最近一次目标记录</dt>
              <dd className="mt-1 text-foreground">
                {lastProbe ? (
                  <>
                    <time dateTime={lastProbe.sampled_at}>{nodeTime(lastProbe.sampled_at)}</time>
                    {lastProbe.expired && '（已过期）'}
                    <span className="block text-(length:--text-xs) text-text-secondary">
                      {lastProbe.count} 个目标，
                      {lastProbe.failed === lastProbe.count
                        ? '全部探测失败'
                        : `${lastProbe.failed} 个探测失败`}
                    </span>
                  </>
                ) : report?.count === 0 ? (
                  '无目标记录'
                ) : (
                  '尚未收到目标记录'
                )}
              </dd>
            </div>
          </dl>
          <fieldset
            disabled={disabled}
            className="flex flex-wrap items-center justify-between gap-4 p-4 sm:px-5"
          >
            <div>
              <span className="font-medium">探测方式</span>
              <p className="text-(length:--text-xs) text-text-secondary">
                {values.probe_method === 'tcp'
                  ? 'TCP 未指定端口时使用 443，相同地址和端口只探测一次。'
                  : 'ICMP 忽略端口，同一主机只探测一次，沿用第一个目标的名称。'}
              </p>
            </div>
            <SegmentedControl
              label="节点探测方式"
              options={[
                { value: 'icmp', label: 'ICMP' },
                { value: 'tcp', label: 'TCP' },
              ]}
              value={values.probe_method}
              onValueChange={(method) => {
                if (!disabled && (method === 'icmp' || method === 'tcp'))
                  onChange({ probe_method: method });
              }}
            />
          </fieldset>
          {desired?.tcp_probe && (
            <div className="space-y-1 p-4 sm:px-5">
              <div className="font-medium tabular-nums">
                探测并发上限为普通模式 {desired.tcp_probe.concurrency ?? DEFAULT_PROBE_CONCURRENCY}
                ， 低资源模式{' '}
                {desired.tcp_probe.low_resource_concurrency ??
                  DEFAULT_LOW_RESOURCE_PROBE_CONCURRENCY}
              </div>
              <p className="text-(length:--text-xs) text-text-secondary">
                在「系统设置 / 通用」中统一调整，节点独立目标也使用此上限。
              </p>
            </div>
          )}
          <div className="flex flex-wrap items-center justify-between gap-4 p-4 sm:px-5">
            <div className="min-w-0 space-y-0.5">
              <div className="text-(length:--text-sm) font-medium text-foreground">
                目标配置来源
              </div>
              <p className="text-(length:--text-xs) text-text-secondary">
                {values.tcp_global
                  ? localGlobal
                    ? `${singleEngine ? '单引擎模式' : '当前模式'}保留本地目标和探测方式。要由面板指定目标，请选择「节点独立配置」，核对后保存。`
                    : '全局目标由系统设置管理，实际来源以 Agent 反馈为准。'
                  : '最多 30 个目标，填写域名或 IP，可附 TCP 端口。全部留空即关闭本节点探测。'}
              </p>
            </div>
            <fieldset disabled={disabled}>
              <SegmentedControl
                label="目标配置来源"
                options={[
                  { value: 'global', label: '使用全局配置' },
                  { value: 'node', label: '节点独立配置' },
                ]}
                value={values.tcp_global ? 'global' : 'node'}
                onValueChange={(value) => {
                  if (!disabled) onChange({ tcp_global: value === 'global' });
                }}
              />
            </fieldset>
          </div>

          {values.tcp_global ? (
            !localGlobal && (
              <div className="space-y-2.5 p-4 sm:px-5">
                {switchingToGlobal ? (
                  <p className="text-(length:--text-xs) text-text-secondary">
                    保存后将自动同步系统设置中的最新全局名称和目标。
                  </p>
                ) : inheritedTargets.length > 0 ? (
                  <>
                    <div className="flex items-center justify-between gap-2 text-(length:--text-xs) text-text-secondary">
                      <span className="font-medium tabular-nums">
                        全局配置的目标（{inheritedTargets.length}）
                      </span>
                      <span className="text-text-muted">只读继承</span>
                    </div>
                    <div className="divide-y-[1px] divide-border rounded-(--radius-control) border-[1px] border-border bg-surface-muted">
                      {inheritedTargets.map((item, idx) => (
                        <div
                          key={`${item.name}:${item.target}`}
                          className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-(length:--text-xs)"
                        >
                          <div className="flex min-w-0 items-center gap-2.5">
                            <span className="text-text-secondary tabular-nums">{idx + 1}</span>
                            <span className="truncate font-medium text-foreground">
                              {item.name || `目标 ${idx + 1}`}
                            </span>
                          </div>
                          <span className="wrap-anywhere font-mono text-text-secondary tabular-nums">
                            {item.target}
                          </span>
                        </div>
                      ))}
                    </div>
                  </>
                ) : (
                  <p className="text-(length:--text-xs) text-text-secondary">
                    {desired
                      ? '当前全局探测目标为空，可在系统设置中统一配置。'
                      : '尚未读取探测目标配置。'}
                  </p>
                )}
              </div>
            )
          ) : (
            <div className="p-4 sm:px-5">
              <TCPProbeFields
                rows={values.tcp_targets}
                disabled={disabled}
                onChange={(rows) => onChange({ tcp_targets: rows })}
              />
            </div>
          )}
        </div>
      </section>
    </div>
  );
}
