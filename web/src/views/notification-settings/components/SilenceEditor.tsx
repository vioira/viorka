import { useState } from 'react';
import type { AlertRule, AlertSilence } from '@/api/alerts';
import { Button } from '@/components/arc/button/button';
import { Input } from '@/components/arc/input/input';
import { Select } from '@/components/arc/select/select';

export const recurrenceLabels = { once: '仅一次', daily: '每天', weekly: '每周' };
export default function SilenceEditor({
  initial,
  rules,
  pending,
  save,
  cancel,
}: {
  initial: AlertSilence;
  rules: AlertRule[];
  pending: boolean;
  save: (s: AlertSilence) => void;
  cancel: () => void;
}) {
  const [value, set] = useState(initial);
  const [start, setStart] = useState(initial.starts_at.slice(0, 16));
  const [end, setEnd] = useState(initial.ends_at.slice(0, 16));
  const duration = Date.parse(`${end}Z`) - Date.parse(`${start}Z`);
  const period =
    value.recurrence === 'once' ? Infinity : (value.recurrence === 'daily' ? 1 : 7) * 86400000;
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        if (duration > 0 && duration <= period)
          save({
            ...value,
            starts_at: new Date(`${start}Z`).toISOString(),
            ends_at: new Date(`${end}Z`).toISOString(),
          });
      }}
    >
      <fieldset disabled={pending} className="space-y-4">
        <Input
          label="窗口名称"
          value={value.name}
          required
          maxLength={100}
          onChange={(e) => set({ ...value, name: e.target.value })}
        />
        <Select
          label="静默范围"
          value={value.rule_id || 'all-rules'}
          options={[
            { value: 'all-rules', label: '全部告警' },
            ...rules.map((r) => ({ value: r.id, label: r.name })),
          ]}
          onValueChange={(id) => set({ ...value, rule_id: id === 'all-rules' ? '' : id })}
        />
        <Select
          label="重复周期"
          value={value.recurrence}
          options={Object.entries(recurrenceLabels).map(([value, label]) => ({ value, label }))}
          onValueChange={(r) => set({ ...value, recurrence: r as AlertSilence['recurrence'] })}
        />
        <Input
          label="开始时间（UTC）"
          type="datetime-local"
          value={start}
          required
          onChange={(e) => setStart(e.target.value)}
        />
        <Input
          label="结束时间（UTC）"
          type="datetime-local"
          value={end}
          required
          onChange={(e) => setEnd(e.target.value)}
          description="结束须晚于开始，窗口时长最多为一个重复周期。"
        />
        <div className="flex gap-2">
          <Button type="submit" disabled={!(duration > 0 && duration <= period)} loading={pending}>
            保存窗口
          </Button>
          <Button type="button" variant="secondary" onClick={cancel}>
            取消
          </Button>
        </div>
      </fieldset>
    </form>
  );
}
