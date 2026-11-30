import { GripVertical, Plus, X } from 'lucide-react';
import { Reorder, useDragControls, useReducedMotion } from 'motion/react';
import { MAX_TCP_PROBE_TARGETS } from '@/api/telemetry';
import { Button } from '@/components/arc/button/button';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { Input } from '@/components/arc/input/input';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';

export type TCPProbeRow = {
  method: 'icmp' | 'tcp';
  id: number;
  name: string;
  target: string;
  selected: boolean;
};

export function tcpProbeRows(
  targets: string[] = [],
  names: string[] = [],
  display?: string[] | null,
): TCPProbeRow[] {
  return targets.map((target, index) => ({
    id: index,
    name: names[index] ?? '',
    method: target.startsWith('icmp:') ? 'icmp' : 'tcp',
    target: target.replace(/^icmp:/, ''),
    selected: display?.includes(target) ?? index < 3,
  }));
}

export function probeAddress(row: TCPProbeRow) {
  return (row.method === 'icmp' ? 'icmp:' : '') + row.target.trim();
}

export function tcpProbeConfig(rows: TCPProbeRow[]) {
  const filled = rows
    .map((row) => ({ ...row, name: row.name.trim(), target: row.target.trim() }))
    .filter((row) => row.name || row.target);
  if (filled.some((row) => !row.target)) throw new Error('请填写名称对应的探测目标地址。');
  if (filled.length > MAX_TCP_PROBE_TARGETS) throw new Error('最多填写 30 个延迟探测目标。');
  return { targets: filled.map(probeAddress), names: filled.map((row) => row.name) };
}

type EditorProps = {
  rows: TCPProbeRow[];
  disabled: boolean;
  chooseDisplay?: boolean;
  onChange: (rows: TCPProbeRow[]) => void;
};

function TargetRow({
  row,
  index,
  rows,
  chooseDisplay,
  disabled,
  onChange,
}: EditorProps & { row: TCPProbeRow; index: number }) {
  const controls = useDragControls();
  const reduced = useReducedMotion();
  const label = row.name || row.target || `目标 ${index + 1}`;
  const update = (patch: Partial<TCPProbeRow>) =>
    onChange(rows.map((item) => (item.id === row.id ? { ...item, ...patch } : item)));
  return (
    <Reorder.Item
      value={row}
      dragListener={false}
      dragControls={controls}
      layout="position"
      transition={{ duration: reduced ? 0 : 0.25, ease: 'easeOut' }}
      className="flex min-w-0 items-center gap-2 bg-surface"
    >
      <Button
        type="button"
        size="sm"
        variant="ghost"
        disabled={disabled || rows.length < 2}
        className="touch-none cursor-grab px-1! active:cursor-grabbing"
        aria-label={`调整${label}顺序，当前位置 ${index + 1}，使用上下方向键移动`}
        title="拖拽排序，或按上下方向键移动"
        onPointerDown={(event) => controls.start(event)}
        onKeyDown={(event) => {
          if (event.key !== 'ArrowUp' && event.key !== 'ArrowDown') return;
          event.preventDefault();
          const next = index + (event.key === 'ArrowUp' ? -1 : 1);
          if (next < 0 || next >= rows.length) return;
          const sorted = rows.slice();
          sorted.splice(index, 1);
          sorted.splice(next, 0, row);
          onChange(sorted);
        }}
      >
        <GripVertical size={16} aria-hidden />
        <span className="text-(length:--text-xs) tabular-nums">{index + 1}</span>
      </Button>
      <div className="grid min-w-0 flex-1 gap-2 sm:grid-cols-[auto_minmax(0,1fr)_minmax(0,1.4fr)]">
        <SegmentedControl
          label={`目标 ${index + 1} 探测方式`}
          options={[
            { value: 'icmp', label: 'ICMP' },
            { value: 'tcp', label: 'TCP' },
          ]}
          value={row.method}
          onValueChange={(method) => {
            if (method === row.method || (method !== 'tcp' && method !== 'icmp')) return;
            const host = row.target.replace(/^\[(.+)\]:\d+$|^([^:]+):\d+$/, '$1$2');
            update({
              method,
              target:
                method === 'icmp'
                  ? host
                  : host
                    ? host.includes(':')
                      ? `[${host}]:443`
                      : `${host}:443`
                    : '',
            });
          }}
        />
        <Input
          label={`探测 ${index + 1} 名称`}
          hideLabel
          value={row.name}
          maxLength={64}
          placeholder="名称（可选）"
          onChange={(event) => update({ name: event.target.value })}
        />
        <Input
          label={`探测 ${index + 1} 目标`}
          hideLabel
          value={row.target}
          maxLength={259}
          placeholder={row.method === 'tcp' ? 'example.com:443' : 'example.com'}
          onChange={(event) =>
            update({
              target: event.target.value,
              selected: row.selected && !!event.target.value.trim(),
            })
          }
        />
      </div>
      {chooseDisplay && (
        <Checkbox
          checked={row.selected}
          aria-label={`在列表展示${label}`}
          disabled={
            disabled ||
            !row.target.trim() ||
            (!row.selected && rows.filter((item) => item.selected).length >= 8)
          }
          onCheckedChange={(checked) => update({ selected: checked === true })}
        />
      )}
      <Button
        type="button"
        size="sm"
        variant="ghost"
        disabled={disabled}
        aria-label={`移除探测目标 ${index + 1}`}
        onClick={() => onChange(rows.filter((item) => item.id !== row.id))}
      >
        <X size={16} aria-hidden />
      </Button>
    </Reorder.Item>
  );
}

export default function TCPProbeFields(props: EditorProps) {
  const { rows, disabled, onChange } = props;
  return (
    <fieldset disabled={disabled} className="min-w-0 space-y-3">
      <Reorder.Group
        axis="y"
        values={rows}
        onReorder={(sorted) => {
          if (!disabled) onChange(sorted);
        }}
        aria-label="延迟探测目标顺序"
        className="space-y-3"
      >
        {rows.map((row, index) => (
          <TargetRow key={row.id} {...props} row={row} index={index} />
        ))}
      </Reorder.Group>
      <Button
        type="button"
        size="sm"
        variant="secondary"
        disabled={disabled || rows.length >= MAX_TCP_PROBE_TARGETS}
        onClick={() =>
          onChange([
            ...rows,
            {
              id: Math.max(-1, ...rows.map((item) => item.id)) + 1,
              method: 'icmp',
              name: '',
              target: '',
              selected: false,
            },
          ])
        }
      >
        <Plus size={16} aria-hidden />
        添加探测目标
      </Button>
    </fieldset>
  );
}
