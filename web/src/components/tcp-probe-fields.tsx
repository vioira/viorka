import { ArrowDown, ArrowUp, GripVertical, Plus, X } from 'lucide-react';
import { Reorder, useDragControls, useReducedMotion } from 'motion/react';
import { useEffect, useRef } from 'react';
import { parseProbeTarget, probeTargetKey } from '@/api/tcp-probe-target';
import { MAX_TCP_PROBE_TARGETS } from '@/api/telemetry';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { Input } from '@/components/arc/input/input';

export type TCPProbeRow = {
  id: number;
  name: string;
  target: string;
  selected: boolean;
};

export type ProbePortMeta = {
  kind: 'empty' | 'port' | 'default' | 'invalid';
  label: string;
};

export function probePortMeta(target: string): ProbePortMeta {
  const trimmed = target.trim();
  if (!trimmed) return { kind: 'empty', label: '待填写' };
  const parsed = parseProbeTarget(probeAddress({ target: trimmed }));
  if ('error' in parsed) {
    return { kind: 'invalid', label: parsed.error === 'port' ? '端口无效' : '地址无效' };
  }
  if (parsed.port) return { kind: 'port', label: `端口 :${parsed.port}` };
  return { kind: 'default', label: '默认端口' };
}

export function tcpProbeRows(
  targets: string[] = [],
  names: string[] = [],
  display?: string[] | null,
): TCPProbeRow[] {
  const selected = display && new Set(display.map(probeTargetKey).filter(Boolean));
  return targets.map((target, index) => ({
    id: index,
    name: names[index] ?? '',
    target: target.replace(/^icmp:/, ''),
    selected: selected?.has(probeTargetKey(target)) ?? index < 3,
  }));
}

export function probeAddress(row: Pick<TCPProbeRow, 'target'>) {
  const address = row.target.trim();
  // A port is optional endpoint data. The node determines how to probe it.
  return address.startsWith('icmp:') || /^(?:\[[^\]]+\]|[^:]+):[^:]*$/.test(address)
    ? address
    : `icmp:${address}`;
}

export function tcpProbeConfig(rows: TCPProbeRow[]) {
  const targets: string[] = [];
  const names: string[] = [];
  const seen = new Map<string, number>();
  for (const [index, row] of rows.entries()) {
    const name = row.name.trim();
    if (!name && !row.target.trim()) continue;
    if (!row.target.trim()) throw new Error(`请填写目标 ${index + 1} 的探测地址。`);
    if ([...name].length > 64) throw new Error(`目标 ${index + 1} 的名称不能超过 64 个字符。`);
    const address = probeAddress(row);
    const parsed = parseProbeTarget(address);
    if ('error' in parsed) {
      throw new Error(
        parsed.error === 'port'
          ? `目标 ${index + 1} 的端口须为 1 至 65535 的整数。`
          : `目标 ${index + 1} 地址无效。请填写域名或单播 IP，IPv6 带端口时请使用方括号。`,
      );
    }
    if (seen.has(parsed.key))
      throw new Error(
        `目标 ${index + 1} 与目标 ${seen.get(parsed.key)} 重复，请修改或移除一个目标。`,
      );
    seen.set(parsed.key, index + 1);
    targets.push(address);
    names.push(name);
  }
  if (targets.length > MAX_TCP_PROBE_TARGETS) throw new Error('最多填写 30 个延迟探测目标。');
  return { targets, names };
}

type EditorProps = {
  rows: TCPProbeRow[];
  disabled: boolean;
  chooseDisplay?: boolean;
  onChange: (rows: TCPProbeRow[]) => void;
  onRemove?: (removed: TCPProbeRow, index: number) => void;
  searchQuery?: string;
  onClearSearch?: () => void;
};

function portBadgeTone(kind: ProbePortMeta['kind']): 'neutral' | 'info' | 'danger' {
  if (kind === 'invalid') return 'danger';
  if (kind === 'port') return 'info';
  return 'neutral';
}

function TargetRow({
  row,
  index,
  rows,
  chooseDisplay,
  disabled,
  filtering,
  selectedCount,
  autoFocusName,
  onFocused,
  onChange,
  onRemove,
}: {
  row: TCPProbeRow;
  index: number;
  rows: TCPProbeRow[];
  chooseDisplay?: boolean;
  disabled: boolean;
  filtering: boolean;
  selectedCount: number;
  autoFocusName: boolean;
  onFocused: () => void;
  onChange: (rows: TCPProbeRow[]) => void;
  onRemove?: (removed: TCPProbeRow, index: number) => void;
}) {
  const controls = useDragControls();
  const reduced = useReducedMotion();
  const nameRef = useRef<HTMLInputElement>(null);
  const label = row.name || row.target || `目标 ${index + 1}`;
  const portMeta = probePortMeta(row.target);
  const reorderDisabled = disabled || filtering || rows.length < 2;

  useEffect(() => {
    if (!autoFocusName) return;
    nameRef.current?.focus();
    nameRef.current?.scrollIntoView?.({ block: 'nearest' });
    onFocused();
  }, [autoFocusName, onFocused]);

  const update = (patch: Partial<TCPProbeRow>) =>
    onChange(rows.map((item) => (item.id === row.id ? { ...item, ...patch } : item)));

  const moveBy = (delta: -1 | 1) => {
    if (reorderDisabled) return;
    const next = index + delta;
    if (next < 0 || next >= rows.length) return;
    const sorted = rows.slice();
    sorted.splice(index, 1);
    sorted.splice(next, 0, row);
    onChange(sorted);
  };

  const handleRemove = () => {
    onChange(rows.filter((item) => item.id !== row.id));
    onRemove?.(row, index);
  };

  const displayDisabled = disabled || !row.target.trim() || (!row.selected && selectedCount >= 8);

  const desktopCols = chooseDisplay
    ? 'sm:grid-cols-[3.5rem_minmax(0,0.85fr)_minmax(0,1.45fr)_4.25rem_2.25rem]'
    : 'sm:grid-cols-[3.5rem_minmax(0,0.85fr)_minmax(0,1.45fr)_2.25rem]';

  return (
    <Reorder.Item
      value={row}
      dragListener={false}
      dragControls={controls}
      layout="position"
      transition={{ duration: reduced ? 0 : 0.2, ease: 'easeOut' }}
      className={`grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-2 gap-y-2.5 bg-surface p-3 sm:gap-2 sm:px-3 sm:py-2.5 ${desktopCols}`}
    >
      {/* Row 1 Left on mobile / Col 1 on desktop: Order handle + mobile port badge */}
      <div className="col-start-1 row-start-1 flex min-w-0 items-center gap-1.5 sm:col-start-1 sm:row-start-1">
        <Button
          type="button"
          size="sm"
          variant="ghost"
          disabled={reorderDisabled}
          className="touch-none cursor-grab px-1! active:cursor-grabbing max-sm:hidden!"
          aria-label={`调整${label}顺序，当前位置 ${index + 1}，使用上下方向键移动`}
          title="拖拽排序，或按上下方向键移动"
          onPointerDown={(event) => controls.start(event)}
          onKeyDown={(event) => {
            if (event.key !== 'ArrowUp' && event.key !== 'ArrowDown') return;
            event.preventDefault();
            moveBy(event.key === 'ArrowUp' ? -1 : 1);
          }}
        >
          <GripVertical size={15} strokeWidth={1.75} aria-hidden="true" />
          <span className="text-(length:--text-xs) tabular-nums">{index + 1}</span>
        </Button>
        <span className="inline-flex h-6 min-w-6 items-center justify-center rounded-(--tooltip-radius) bg-surface-muted px-1.5 text-(length:--text-xs) font-medium text-foreground tabular-nums sm:hidden">
          {index + 1}
        </span>
        <Badge
          size="sm"
          tone={portBadgeTone(portMeta.kind)}
          className="shrink-0 tabular-nums sm:hidden!"
        >
          {portMeta.label}
        </Badge>
      </div>

      {/* Row 1 Right on mobile / Last Col on desktop: Mobile Up/Down + Remove */}
      <div
        className={`col-start-2 row-start-1 flex items-center justify-end gap-1 sm:row-start-1 ${chooseDisplay ? 'sm:col-start-5' : 'sm:col-start-4'}`}
      >
        <Button
          type="button"
          size="sm"
          variant="ghost"
          disabled={reorderDisabled || index === 0}
          className="px-2! sm:hidden!"
          aria-label={`上移${label}`}
          onClick={() => moveBy(-1)}
        >
          <ArrowUp size={15} strokeWidth={1.75} aria-hidden="true" />
        </Button>
        <Button
          type="button"
          size="sm"
          variant="ghost"
          disabled={reorderDisabled || index === rows.length - 1}
          className="px-2! sm:hidden!"
          aria-label={`下移${label}`}
          onClick={() => moveBy(1)}
        >
          <ArrowDown size={15} strokeWidth={1.75} aria-hidden="true" />
        </Button>
        <Button
          type="button"
          size="sm"
          variant="ghost"
          disabled={disabled}
          className="px-2!"
          aria-label={`移除探测目标 ${index + 1}`}
          onClick={handleRemove}
        >
          <X size={16} strokeWidth={1.75} aria-hidden="true" />
        </Button>
      </div>

      {/* Row 2 on mobile / Col 2 on desktop: Name */}
      <div className="col-span-2 row-start-2 min-w-0 sm:col-span-1 sm:col-start-2 sm:row-start-1">
        <Input
          ref={nameRef}
          label={`探测 ${index + 1} 名称`}
          hideLabel
          value={row.name}
          maxLength={64}
          placeholder="名称（可选）"
          onChange={(event) => update({ name: event.target.value })}
        />
      </div>

      {/* Row 3 on mobile / Col 3 on desktop: Target + Desktop port badge */}
      <div className="col-span-2 row-start-3 flex min-w-0 items-center gap-2 sm:col-span-1 sm:col-start-3 sm:row-start-1">
        <div className="min-w-0 flex-1">
          <Input
            label={`探测 ${index + 1} 目标`}
            hideLabel
            value={row.target}
            maxLength={259}
            autoCapitalize="none"
            spellCheck={false}
            className="font-mono"
            placeholder="example.com 或 IP:端口"
            aria-invalid={portMeta.kind === 'invalid' ? true : undefined}
            onChange={(event) =>
              update({
                target: event.target.value,
                selected: row.selected && !!event.target.value.trim(),
              })
            }
          />
        </div>
        <Badge
          size="sm"
          tone={portBadgeTone(portMeta.kind)}
          className="shrink-0 tabular-nums max-sm:hidden!"
        >
          {portMeta.label}
        </Badge>
      </div>

      {/* Row 4 on mobile / Col 4 on desktop: List display checkbox */}
      {chooseDisplay && (
        <div className="col-span-2 row-start-4 flex items-center justify-between pt-0.5 sm:col-span-1 sm:col-start-4 sm:row-start-1 sm:justify-center sm:pt-0">
          <span className="text-(length:--text-xs) text-text-secondary sm:hidden">
            在节点列表展示此线路
          </span>
          <Checkbox
            checked={row.selected}
            aria-label={`在列表展示${label}`}
            disabled={displayDisabled}
            onCheckedChange={(checked) => update({ selected: checked === true })}
          />
        </div>
      )}
    </Reorder.Item>
  );
}

export default function TCPProbeFields(props: EditorProps) {
  const {
    rows,
    disabled,
    chooseDisplay,
    onChange,
    onRemove,
    searchQuery = '',
    onClearSearch,
  } = props;
  const pendingFocusId = useRef<number | null>(null);
  const query = searchQuery.trim().toLowerCase();
  const filtering = query.length > 0;
  const visibleEntries = rows
    .map((row, index) => ({ row, index }))
    .filter(
      ({ row }) =>
        !filtering ||
        row.name.toLowerCase().includes(query) ||
        row.target.toLowerCase().includes(query),
    );
  const selectedCount = rows.filter((item) => item.selected && item.target.trim()).length;

  const addRow = () => {
    if (disabled || rows.length >= MAX_TCP_PROBE_TARGETS) return;
    const nextId = Math.max(-1, ...rows.map((item) => item.id)) + 1;
    pendingFocusId.current = nextId;
    if (filtering) onClearSearch?.();
    onChange([...rows, { id: nextId, name: '', target: '', selected: false }]);
  };

  const desktopHeaderCols = chooseDisplay
    ? 'sm:grid-cols-[3.5rem_minmax(0,0.85fr)_minmax(0,1.45fr)_4.25rem_2.25rem]'
    : 'sm:grid-cols-[3.5rem_minmax(0,0.85fr)_minmax(0,1.45fr)_2.25rem]';

  return (
    <fieldset disabled={disabled} className="min-w-0 space-y-3">
      {rows.length === 0 ? (
        <div className="rounded-(--radius-control) border-[1px] border-dashed border-border bg-surface-muted/40 px-4 py-6 text-center">
          <p className="text-(length:--text-sm) font-medium text-foreground">
            尚未配置延迟探测目标
          </p>
          <p className="mt-1 text-(length:--text-xs) text-text-secondary">
            填写域名或 IP，可选附带 TCP 端口，未附端口时由各节点按默认规则探测。
          </p>
        </div>
      ) : visibleEntries.length === 0 ? (
        <div className="space-y-2 rounded-(--radius-control) border-[1px] border-border bg-surface-muted/40 px-4 py-5 text-center">
          <p className="text-(length:--text-xs) text-text-secondary">
            没有匹配「{searchQuery.trim()}」的探测目标。
          </p>
          {onClearSearch && (
            <Button type="button" size="sm" variant="secondary" onClick={onClearSearch}>
              清除筛选
            </Button>
          )}
        </div>
      ) : (
        <div className="overflow-hidden rounded-(--radius-control) border-[1px] border-border bg-surface">
          <div
            className={`hidden items-center gap-2 border-b-[1px] border-border bg-surface-muted/60 px-3 py-2 text-(length:--text-xs) font-medium text-text-secondary sm:grid ${desktopHeaderCols}`}
            aria-hidden="true"
          >
            <span>顺序</span>
            <span>名称（可选）</span>
            <span>探测地址与端口</span>
            {chooseDisplay && <span className="text-center">列表展示</span>}
            <span />
          </div>
          <Reorder.Group
            axis="y"
            values={rows}
            onReorder={(sorted) => {
              if (!disabled && !filtering) onChange(sorted);
            }}
            aria-label="延迟探测目标顺序"
            className="divide-y-[1px] divide-border"
          >
            {visibleEntries.map(({ row, index }) => (
              <TargetRow
                key={row.id}
                row={row}
                index={index}
                rows={rows}
                chooseDisplay={chooseDisplay}
                disabled={disabled}
                filtering={filtering}
                selectedCount={selectedCount}
                autoFocusName={pendingFocusId.current === row.id}
                onFocused={() => {
                  pendingFocusId.current = null;
                }}
                onChange={onChange}
                onRemove={onRemove}
              />
            ))}
          </Reorder.Group>
        </div>
      )}
      <Button
        type="button"
        size="sm"
        variant="secondary"
        disabled={disabled || rows.length >= MAX_TCP_PROBE_TARGETS}
        onClick={addRow}
      >
        <Plus size={16} strokeWidth={1.75} aria-hidden="true" />
        添加探测目标
      </Button>
    </fieldset>
  );
}
