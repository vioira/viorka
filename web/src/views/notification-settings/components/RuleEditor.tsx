import { useId, useState } from 'react';
import { type AlertConfig, type AlertRule, type Metric, metricLabels } from '@/api/alerts';
import { Button } from '@/components/arc/button/button';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { Drawer, DrawerContent } from '@/components/arc/drawer/drawer';
import { Input } from '@/components/arc/input/input';
import { Select } from '@/components/arc/select/select';
import RuleScopePicker, { useRuleOptions } from './RuleScopePicker';
import { type Scope, scopedRule, scopeOf, trafficThreshold } from './rule-condition';

export function newRule(): AlertRule {
  return {
    id: crypto.randomUUID(),
    name: '',
    metric: 'cpu',
    mode: 'average',
    threshold: 85,
    window_minutes: 5,
    repeat_minutes: 0,
    enabled: true,
    recovery: true,
    nodes: [],
    channels: [],
    template: 'default',
  };
}
function choices(items: Record<string, string>) {
  return Object.entries(items).map(([value, label]) => ({ value, label }));
}
function metricDefaults(metric: Metric): Partial<AlertRule> {
  if (metric === 'offline')
    return { metric, mode: 'duration', window_minutes: 5, threshold: 0, threshold_base: undefined };
  if (metric === 'monthly')
    return { metric, mode: 'percent', window_minutes: 0, threshold: 90, threshold_base: undefined };
  const rate = metric === 'upload' || metric === 'download';
  return {
    metric,
    mode: 'average',
    window_minutes: 5,
    threshold: rate ? 10 : 85,
    threshold_base: rate ? 1024 : undefined,
  };
}
export default function RuleEditor({
  initial,
  config,
  pending,
  save,
  cancel,
  restoreFocus,
}: {
  initial: AlertRule;
  config: AlertConfig;
  pending: boolean;
  save: (r: AlertRule) => void;
  cancel: () => void;
  restoreFocus: (event: Event) => void;
}) {
  const formId = useId();
  const [discard, setDiscard] = useState(false);
  const [r, set] = useState(initial);
  const initialScope = scopeOf(initial);
  const [scope, setScope] = useState<Scope>(initialScope);
  const options = useRuleOptions(scope, r);
  const patch = (v: Partial<AlertRule>) => set((old) => ({ ...old, ...v }));
  const offline = r.metric === 'offline',
    monthly = r.metric === 'monthly',
    builtin = r.id === 'node-offline';
  const traffic = trafficThreshold(r);
  const unit = traffic?.unit ?? (r.metric === 'probe_latency' ? 'ms' : '%');
  const threshold = r.threshold * (traffic?.scale ?? 1);
  const channelOptions = [
    { value: 'in-app', label: '仅站内通知' },
    ...config.channels.map((ch) => ({ value: `channel:${ch.id}`, label: ch.name })),
  ];
  if (initial.channels.length > 1) {
    const names = new Map(config.channels.map((ch) => [ch.id, ch.name]));
    channelOptions.push({
      value: 'original',
      label: initial.channels.map((id) => names.get(id) ?? id).join('、'),
    });
  }
  const draft = scopedRule(r, scope);
  function requestClose() {
    if (pending) return;
    if (
      scope !== initialScope ||
      JSON.stringify(draft) !== JSON.stringify(scopedRule(initial, initialScope))
    )
      setDiscard(true);
    else cancel();
  }
  const form = (
    <form
      id={formId}
      onSubmit={(e) => {
        e.preventDefault();
        if (draft && options.ready && !pending) save(draft);
      }}
    >
      <fieldset
        disabled={pending}
        className="min-w-0 space-y-5 [&_label]:text-foreground! [&_[id$=-description]]:text-text-secondary! [&_input]:border-text-muted! [&_input:focus]:border-(--accent-strong)! [&_[role=combobox]]:border-text-muted!"
      >
        <Input
          required
          maxLength={100}
          label="规则名称"
          value={r.name}
          onChange={(e) => patch({ name: e.target.value })}
        />
        <div className="grid items-start gap-4 tabular-nums md:grid-cols-2">
          <Select
            label="监控项"
            value={r.metric}
            disabled={builtin}
            options={choices(metricLabels)}
            onValueChange={(m) => patch(metricDefaults(m as Metric))}
          />
          {!offline && (
            <Select
              label={monthly ? '阈值类型' : '触发方式'}
              value={r.mode}
              options={choices(
                monthly
                  ? { percent: '周期额度百分比', gb: '累计流量' }
                  : { average: '窗口平均值超过阈值', all: '窗口样本均超过阈值' },
              )}
              onValueChange={(value) => {
                const mode = value as AlertRule['mode'];
                if (!monthly) patch({ mode });
                else if (mode !== r.mode)
                  patch({
                    mode,
                    threshold,
                    threshold_base: trafficThreshold({ ...r, mode }) ? 1024 : undefined,
                  });
              }}
            />
          )}
          {!offline && (
            <Input
              label={`阈值（${unit}）`}
              description={monthly ? undefined : '窗口读数降至阈值的 95% 时恢复。'}
              type="number"
              step="any"
              min={monthly && !traffic ? '0.000001' : '0'}
              required
              max={!monthly && unit === '%' ? 100 : undefined}
              value={Number.isFinite(threshold) ? threshold : ''}
              onChange={(e) =>
                patch({
                  threshold: e.target.valueAsNumber,
                  threshold_base: traffic ? 1024 : undefined,
                })
              }
            />
          )}
          {!monthly &&
            (builtin ? (
              <Select
                label="持续离线时长"
                options={[5, 6, 7, 8, 9, 10, 15, 20, 25, 30, 60].map((n) => ({
                  value: String(n),
                  label: `${n} 分钟`,
                }))}
                value={String(r.window_minutes)}
                onValueChange={(v) => patch({ window_minutes: Number(v) })}
              />
            ) : (
              <Input
                label={offline ? '持续离线时长（分钟）' : '统计窗口（分钟）'}
                type="number"
                min={1}
                max={offline ? 1440 : 60}
                required
                value={Number.isFinite(r.window_minutes) ? r.window_minutes : ''}
                onChange={(e) => patch({ window_minutes: e.target.valueAsNumber })}
              />
            ))}
          <Input
            label="重复提醒间隔（分钟）"
            description="0 表示每次异常只提醒一次。"
            type="number"
            min={0}
            max={43200}
            required
            value={Number.isFinite(r.repeat_minutes) ? r.repeat_minutes : ''}
            onChange={(e) => patch({ repeat_minutes: e.target.valueAsNumber })}
          />
        </div>
        <Select
          label="服务器范围"
          value={scope}
          options={choices({
            all: '全部服务器（含后续新增）',
            some: '指定服务器',
            category: '按节点分组或标签',
          })}
          onValueChange={(value) => setScope(value as Scope)}
        />
        {scope !== 'all' && (
          <RuleScopePicker
            key={scope}
            mode={scope}
            options={options}
            rule={r}
            disabled={pending}
            onChange={patch}
          />
        )}
        {scope !== 'some' && (
          <RuleScopePicker
            mode="exclude"
            options={options}
            rule={r}
            disabled={pending}
            onChange={patch}
          />
        )}
        <Select
          label="通知渠道"
          description="站内通知始终启用"
          options={channelOptions}
          value={
            r.channels.length > 1
              ? 'original'
              : r.channels.length
                ? `channel:${r.channels[0]}`
                : 'in-app'
          }
          onValueChange={(value) => {
            if (value === 'original') patch({ channels: initial.channels });
            else if (value === 'in-app') patch({ channels: [] });
            else if (value.startsWith('channel:'))
              patch({ channels: [value.slice('channel:'.length)] });
          }}
        />
        <Select
          label="通知模板"
          value={r.template}
          options={config.templates.map((t) => ({ value: t.id, label: t.name }))}
          onValueChange={(template) => patch({ template })}
        />
        <div className="flex flex-wrap gap-x-4 gap-y-2">
          <Checkbox
            label="启用规则"
            checked={r.enabled}
            onCheckedChange={(v) => patch({ enabled: v === true })}
          />
          <Checkbox
            label="恢复时发送通知"
            checked={r.recovery}
            onCheckedChange={(v) => patch({ recovery: v === true })}
          />
        </div>
      </fieldset>
    </form>
  );
  return (
    <Drawer
      open
      onOpenChange={(open) => {
        if (!open) requestClose();
      }}
    >
      <DrawerContent
        title={config.rules.some((rule) => rule.id === initial.id) ? '编辑规则' : '添加规则'}
        onCloseAutoFocus={restoreFocus}
        footer={
          <div className="flex flex-wrap justify-end gap-2">
            <Button type="button" variant="secondary" disabled={pending} onClick={requestClose}>
              取消
            </Button>
            <Button
              type="submit"
              form={formId}
              loading={pending}
              disabled={!draft || !options.ready}
            >
              保存规则
            </Button>
          </div>
        }
      >
        {form}
        <Dialog open={discard} onOpenChange={setDiscard}>
          <DialogContent
            title="放弃规则修改？"
            description="关闭后将丢弃这条告警规则尚未保存的修改。"
            footer={
              <>
                <Button variant="secondary" onClick={() => setDiscard(false)}>
                  继续编辑
                </Button>
                <Button variant="danger" onClick={cancel}>
                  放弃修改
                </Button>
              </>
            }
          />
        </Dialog>
      </DrawerContent>
    </Drawer>
  );
}
