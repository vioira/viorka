import { useCallback, useEffect, useRef, useState } from 'react';
import { type AlertConfig, type AlertRule, type Metric, metricLabels } from '@/api/alerts';
import { listAllNodes, type NodeRecord } from '@/api/nodes';
import { type Category, readCatalog } from '@/api/public-status';
import { Button } from '@/components/arc/button/button';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { Input } from '@/components/arc/input/input';
import { MultiSelect } from '@/components/arc/multi-select/multi-select';
import { Select } from '@/components/arc/select/select';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import { trafficThreshold } from './rule-condition';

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
}: {
  initial: AlertRule;
  config: AlertConfig;
  pending: boolean;
  save: (r: AlertRule) => void;
  cancel: () => void;
}) {
  const [r, set] = useState(initial);
  const [scope, setScope] = useState(
    r.categories?.length ? 'category' : r.nodes.length ? 'some' : 'all',
  );
  const some = scope === 'some';
  const [categories, setCategories] = useState<Category[] | null>(null);
  const [nodes, setNodes] = useState<NodeRecord[] | null>(null);
  const request = useRef<AbortController | null>(null);
  const [loadingNodes, setLoadingNodes] = useState(false);
  const [, report] = useToastFeedback('error', 'notifications-nodes');
  const loadNodes = useCallback(async () => {
    request.current?.abort();
    const ctl = new AbortController();
    request.current = ctl;
    setLoadingNodes(true);
    try {
      const next = await listAllNodes(ctl.signal, false);
      if (!ctl.signal.aborted) setNodes(next);
    } catch (e) {
      if (!ctl.signal.aborted) report((e as Error).message);
    } finally {
      if (!ctl.signal.aborted) setLoadingNodes(false);
    }
  }, [report]);
  useEffect(() => {
    if (some) void loadNodes();
    return () => request.current?.abort();
  }, [some, loadNodes]);
  useEffect(() => {
    if (scope !== 'category') return;
    const ctl = new AbortController();
    void readCatalog(ctl.signal)
      .then((c) => {
        if (!ctl.signal.aborted) setCategories(c.items);
      })
      .catch((e) => {
        if (!ctl.signal.aborted) report(e.message);
      });
    return () => ctl.abort();
  }, [scope, report]);
  const patch = (v: Partial<AlertRule>) => set((old) => ({ ...old, ...v }));
  const offline = r.metric === 'offline',
    monthly = r.metric === 'monthly',
    builtin = r.id === 'node-offline';
  const traffic = trafficThreshold(r);
  const unit = traffic?.unit ?? (r.metric === 'probe_latency' ? 'ms' : '%');
  const threshold = r.threshold * (traffic?.scale ?? 1);
  const nodeOptions = (nodes ?? []).map((n) => ({ value: n.id, label: n.name }));
  const availableNodes = new Set(nodeOptions.map((n) => n.value));
  for (const id of r.nodes) {
    if (!availableNodes.has(id))
      nodeOptions.push({ value: id, label: nodes ? `已移除的服务器 ${id}` : id });
  }
  const categoryOptions = (categories ?? []).map((c) => ({
    value: c.id,
    label: (c.kind === 'group' ? '分组 / ' : '标签 / ') + c.name,
  }));
  for (const id of r.categories ?? []) {
    if (!categoryOptions.some((option) => option.value === id))
      categoryOptions.push({ value: id, label: categories ? '已移除的分组或标签' : id });
  }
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
  const scopeIncomplete =
    (some && (!nodes || !r.nodes.length)) ||
    (scope === 'category' && (!categories || !r.categories?.length));
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        if (scopeIncomplete || pending) return;
        save({
          ...r,
          nodes: some ? r.nodes : [],
          categories: scope === 'category' ? r.categories : [],
        });
      }}
    >
      <fieldset disabled={pending} className="min-w-0 space-y-5">
        <Input
          required
          maxLength={100}
          label="规则名称"
          value={r.name}
          onChange={(e) => patch({ name: e.target.value })}
        />
        <div className="grid gap-4 md:grid-cols-2">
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
          onValueChange={setScope}
        />
        {scope === 'category' && (
          <MultiSelect
            label="匹配任一分组或标签"
            value={r.categories ?? []}
            disabled={!categories || pending}
            options={categoryOptions}
            onValueChange={(categories) => patch({ categories })}
          />
        )}
        {some && (
          <div className="space-y-2">
            <MultiSelect
              label="服务器"
              value={r.nodes}
              options={nodeOptions}
              disabled={pending || !nodes || !nodeOptions.length}
              placeholder={
                !nodes
                  ? loadingNodes
                    ? '正在读取服务器…'
                    : '服务器尚未读取'
                  : nodeOptions.length
                    ? '选择服务器'
                    : '暂无服务器'
              }
              onValueChange={(nodes) => patch({ nodes })}
            />
            {!loadingNodes && !nodes && (
              <Button
                type="button"
                variant="secondary"
                disabled={pending}
                onClick={() => void loadNodes()}
              >
                重新读取服务器
              </Button>
            )}
          </div>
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
        <div className="flex flex-wrap gap-2">
          <Button type="submit" loading={pending} disabled={scopeIncomplete}>
            保存规则
          </Button>
          <Button type="button" variant="secondary" onClick={cancel}>
            取消
          </Button>
        </div>
      </fieldset>
    </form>
  );
}
