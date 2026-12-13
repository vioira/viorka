import { Save, Undo2 } from 'lucide-react';
import { useId, useState } from 'react';
import { type PanelSettings, probeConcurrency } from '@/api/settings';
import { isProbeConcurrency, MAX_PROBE_CONCURRENCY } from '@/api/telemetry';
import { Button } from '@/components/arc/button/button';
import { Input } from '@/components/arc/input/input';

const fields = [
  { key: 'tcp_probe_concurrency', label: '普通模式并发数' },
  { key: 'tcp_probe_low_resource_concurrency', label: '低资源模式并发数' },
] as const;
type Draft = Partial<Record<(typeof fields)[number]['key'], string>>;

export default function ProbeConcurrencySettings({
  current,
  admin,
  disabled,
  saving,
  onSave,
}: {
  current?: PanelSettings;
  admin: boolean;
  disabled: boolean;
  saving: boolean;
  onSave: (next: PanelSettings) => Promise<boolean>;
}) {
  const headingId = useId();
  const [draft, setDraft] = useState<Draft>({});
  const saved = current && probeConcurrency(current);
  const values = fields.map(({ key, label }) => {
    const value = draft[key] ?? String(saved?.[key] ?? '');
    const invalid = !/^\d+$/.test(value) || !isProbeConcurrency(Number(value));
    return { key, label, value, invalid, changed: invalid || Number(value) !== saved?.[key] };
  });
  const dirty = !!current && values.some((field) => field.changed);
  const canSave = dirty && !disabled && !values.some((field) => field.invalid);

  return (
    <section aria-labelledby={headingId} className="v-card">
      <h2 id={headingId} className="v-card-title">
        探测并发上限
      </h2>
      <p className="v-card-description">
        每个节点同时探测的目标数，适用于全局目标和节点独立目标。可设置为 1 至 30。
      </p>
      <form
        className="mt-4 space-y-4"
        aria-busy={saving}
        onSubmit={async (event) => {
          event.preventDefault();
          if (!current || !canSave) return;
          const next = { ...current };
          for (const { key, value } of values) next[key] = Number(value);
          if (await onSave(next)) setDraft({});
        }}
      >
        <fieldset disabled={disabled} className="grid min-w-0 gap-4 sm:grid-cols-2">
          {values.map(({ key, label, value, invalid }) => (
            <Input
              key={key}
              name={key}
              label={label}
              type="number"
              inputMode="numeric"
              min={1}
              max={MAX_PROBE_CONCURRENCY}
              step={1}
              required
              className="tabular-nums"
              placeholder="尚未读取"
              value={value}
              error={current && invalid ? '请输入 1 至 30 的整数。' : undefined}
              onChange={(event) => setDraft({ ...draft, [key]: event.target.value })}
            />
          ))}
        </fieldset>
        {admin && (
          <div className="flex flex-wrap justify-end gap-2">
            {dirty && (
              <Button
                type="button"
                variant="secondary"
                size="sm"
                disabled={disabled}
                onClick={() => setDraft({})}
              >
                <Undo2 size={14} strokeWidth={1.75} aria-hidden="true" />
                放弃更改
              </Button>
            )}
            <Button type="submit" size="sm" disabled={!canSave} loading={saving}>
              <Save size={14} strokeWidth={1.75} aria-hidden="true" />
              保存探测并发
            </Button>
          </div>
        )}
      </form>
    </section>
  );
}
