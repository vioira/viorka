import { useState } from 'react';
import type { AlertRule, AlertSilence } from '@/api/alerts';
import { Button } from '@/components/arc/button/button';
import { Input } from '@/components/arc/input/input';
import { Select } from '@/components/arc/select/select';
import { DateField, TimeField } from '@/components/date-time-fields';

export const recurrenceLabels = { once: '仅一次', daily: '每天', weekly: '每周' };

type UtcMinute = { date: string; time: string };

function utcMinute(instant: string): UtcMinute {
  const ms = Date.parse(instant);
  const utc = Number.isFinite(ms) ? new Date(ms).toISOString() : '';
  return { date: utc.slice(0, 10), time: utc.slice(11, 16) };
}

export function silenceInterval(
  start: UtcMinute,
  end: UtcMinute,
  recurrence: AlertSilence['recurrence'],
) {
  if (!start.date || !start.time || !end.date || !end.time) return null;
  const from = Date.parse(`${start.date}T${start.time}:00Z`);
  const to = Date.parse(`${end.date}T${end.time}:00Z`);
  const period = recurrence === 'once' ? Infinity : (recurrence === 'daily' ? 1 : 7) * 86400000;
  if (!(to > from && to - from <= period)) return null;
  return { starts_at: new Date(from).toISOString(), ends_at: new Date(to).toISOString() };
}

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
  const [start, setStart] = useState(() => utcMinute(initial.starts_at));
  const [end, setEnd] = useState(() => utcMinute(initial.ends_at));
  const interval = silenceInterval(start, end, value.recurrence);
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        if (!pending && interval) save({ ...value, ...interval });
      }}
    >
      <fieldset disabled={pending} className="@container min-w-0 space-y-4">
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
        {[
          { label: '开始', fields: start, update: setStart },
          { label: '结束', fields: end, update: setEnd },
        ].map(({ label, fields, update }) => (
          <div key={label} className="grid grid-cols-1 gap-3 @sm:grid-cols-[minmax(0,1fr)_9rem]">
            <DateField
              label={`${label}日期（UTC）`}
              value={fields.date}
              disabled={pending}
              onChange={(date) => update({ ...fields, date })}
            />
            <TimeField
              label={`${label}时间（UTC）`}
              value={fields.time}
              disabled={pending}
              onChange={(time) => update({ ...fields, time })}
            />
          </div>
        ))}
        <p className="text-(length:--text-xs) text-text-secondary">
          结束须晚于开始，窗口时长最多为一个重复周期。
        </p>
        <div className="flex gap-2">
          <Button type="submit" disabled={!interval || pending} loading={pending}>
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
