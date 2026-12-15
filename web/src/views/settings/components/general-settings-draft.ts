import type { PanelSettings } from '@/api/settings';
import { probeAddress, tcpProbeConfig, tcpProbeRows } from '@/components/tcp-probe-fields';

const labels = {
  name: '面板名称',
  origin: '公开 Origin',
  heartbeatTimeout: '离线心跳超时（秒）',
};
export type PanelField = keyof typeof labels;
export type PanelDraft = Partial<Record<PanelField, { base: string; value: string }>>;
export type SettingDifference = { label: string; saved: string; local: string };

function panelFields(current?: PanelSettings) {
  return {
    name: current?.panel_name ?? '',
    origin: current?.public_origin ?? '',
    heartbeatTimeout: current ? String(current.heartbeat_timeout_seconds) : '',
  };
}

// Keep only edited fields. A reload can advance the revision and unrelated values
// without granting permission to overwrite someone else's edit to the same field.
export function editPanelField(
  draft: PanelDraft,
  current: PanelSettings,
  field: PanelField,
  value: string,
): PanelDraft {
  const saved = panelFields(current)[field];
  const next = { ...draft };
  if (value === saved) delete next[field];
  else next[field] = { base: draft[field]?.base ?? saved, value };
  return next;
}

export function panelForm(current: PanelSettings | undefined, draft: PanelDraft) {
  const values = panelFields(current);
  const conflicts: SettingDifference[] = [];
  let remaining = draft;
  for (const field of Object.keys(draft) as PanelField[]) {
    const edit = draft[field];
    const saved = values[field];
    if (!edit || edit.value === saved) {
      if (remaining === draft) remaining = { ...draft };
      delete remaining[field];
      continue;
    }
    values[field] = edit.value;
    if (edit.base !== saved) {
      conflicts.push({ label: labels[field], saved, local: edit.value });
    }
  }
  return { values, changed: Object.keys(remaining).length, conflicts, remaining };
}

export function probeFields(current?: PanelSettings) {
  return {
    rows: tcpProbeRows(
      current?.tcp_probe_targets,
      current?.tcp_probe_names,
      current?.tcp_probe_display_targets,
    ),
    customDisplay: current?.tcp_probe_display_targets != null,
  };
}

type ProbeFields = ReturnType<typeof probeFields>;
// Addresses, names and displayed targets are linked by position or address.
// Compare them together, ignoring temporary row IDs and inactive checkboxes.
export function probeKey({ rows, customDisplay }: ProbeFields) {
  return JSON.stringify([
    customDisplay,
    rows.map(({ name, target, selected }) => [name, target, customDisplay && selected]),
  ]);
}

export type ProbeDraft = ProbeFields & { base: string };

export function editProbes(previous: ProbeDraft | null, saved: string, fields: ProbeFields) {
  return probeKey(fields) === saved ? null : { ...fields, base: previous?.base ?? saved };
}

function describeProbes({ rows, customDisplay }: ProbeFields) {
  const display = customDisplay ? '手动选择' : '自动展示前 3 个';
  return [
    display,
    ...rows.map((row) =>
      [row.name, row.target, customDisplay && row.selected && '已选'].filter(Boolean).join(' '),
    ),
  ].join('\n');
}

export function probeUpdate(current: PanelSettings, draft: ProbeDraft) {
  const { targets, names } = tcpProbeConfig(draft.rows);
  const display = draft.customDisplay
    ? draft.rows.filter((row) => row.selected && row.target.trim()).map(probeAddress)
    : null;
  const saved = probeFields(current);
  const savedKey = probeKey(saved);
  const conflicts: SettingDifference[] = [];
  if (draft.base !== savedKey && probeKey(draft) !== savedKey) {
    conflicts.push({
      label: '全局延迟探测目标',
      saved: describeProbes(saved),
      local: describeProbes(draft),
    });
  }
  return {
    next: {
      ...current,
      tcp_probe_targets: targets,
      tcp_probe_names: names,
      tcp_probe_display_targets: display,
    },
    shown: display?.length ?? Math.min(targets.length, 3),
    conflicts,
  };
}
