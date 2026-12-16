import { AlertTriangle, Lock, Save, Undo2 } from 'lucide-react';
import { useEffect, useId, useMemo, useRef, useState } from 'react';
import { useOutletContext } from 'react-router';
import { ApiError } from '@/api/client';
import { type PanelSettings, saveSettings } from '@/api/settings';
import { MAX_TCP_PROBE_TARGETS } from '@/api/telemetry';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogClose, DialogContent } from '@/components/arc/dialog/dialog';
import { Input } from '@/components/arc/input/input';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import { Switch } from '@/components/arc/switch/switch';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import InitialSkeleton from '@/components/initial-skeleton';
import { FilterSearch } from '@/components/mobile-filters';
import { RefreshButton } from '@/components/refresh-button';
import TCPProbeFields, { type TCPProbeRow } from '@/components/tcp-probe-fields';
import type { PanelContext } from '@/layouts/PanelContext';
import { panelOrigin } from '@/utils/panel-origin';
import {
  editPanelField,
  editProbes,
  type PanelDraft,
  type PanelField,
  type ProbeDraft,
  panelForm,
  probeFields,
  probeKey,
  probeUpdate,
  type SettingDifference,
} from './general-settings-draft';
import ProbeConcurrencySettings from './ProbeConcurrencySettings';

type SettingsAction =
  | 'panel'
  | 'tcp_probe_targets'
  | 'tcp_probe_concurrency'
  | 'realtime_updates'
  | 'subscription_portal_header';

type SettingsReview = {
  conflicts: SettingDifference[];
  origin?: { from: string; to: string };
  save: () => void;
};

const HEARTBEAT_PRESETS = [
  { value: 60, label: '60s', note: '默认' },
  { value: 120, label: '120s', note: '常规' },
  { value: 300, label: '300s', note: '宽松' },
  { value: 600, label: '600s', note: '慢链路' },
] as const;

const MAX_DISPLAY_TARGETS = 8;

export function validatePublicOrigin(value: string, activeOrigin = ''): string {
  return panelOrigin(value, activeOrigin).error;
}

export function validateHeartbeatTimeout(value: string): string {
  const trimmed = value.trim();
  if (!trimmed) return '请填写离线心跳超时时间。';
  const seconds = Number(trimmed);
  if (!Number.isInteger(seconds) || seconds < 60 || seconds > 3600) {
    return '请输入 60 至 3600 之间的整数秒。';
  }
  return '';
}

export default function GeneralSettings() {
  const context = useOutletContext<PanelContext>();
  const available = Boolean(context.panelSettings);
  const initialLoading = !available && !context.settingsError;

  if (initialLoading) {
    return (
      <div className="min-w-0 max-w-7xl">
        <div className="grid min-w-0 max-w-3xl grid-cols-1 items-start gap-6 xl:max-w-none xl:grid-cols-[minmax(0,27rem)_minmax(0,1fr)]">
          <div className="min-w-0 space-y-6">
            <section className="v-card">
              <InitialSkeleton label="正在加载面板基础设置" lines={5} />
            </section>
            <section className="v-card">
              <InitialSkeleton label="正在加载同步行为设置" lines={2} />
            </section>
          </div>
          <div className="min-w-0 space-y-6">
            <section className="v-card">
              <InitialSkeleton label="正在加载探测并发设置" lines={2} />
            </section>
            <section className="v-card">
              <InitialSkeleton label="正在加载全局探测目标" lines={6} />
            </section>
          </div>
        </div>
      </div>
    );
  }

  return <GeneralForm context={context} />;
}

function GeneralForm({ context }: { context: PanelContext }) {
  const panelHeadingId = useId();
  const behaviorHeadingId = useId();
  const probeHeadingId = useId();
  const realtimeLabelId = useId();
  const { toast, dismiss } = useToastStack();

  const admin = context.user.role === 'admin';
  const available = Boolean(context.panelSettings);
  const current = context.panelSettings?.settings;
  const activeOrigin = context.panelSettings?.active_origin ?? current?.public_origin ?? '';

  const [panelDraft, setPanelDraft] = useState<PanelDraft>({});
  const [probeDraft, setProbeDraft] = useState<ProbeDraft | null>(null);
  const [probeQuery, setProbeQuery] = useState('');
  const [pending, setPending] = useState<SettingsAction | null>(null);
  const [reloading, setReloading] = useState(false);
  const [review, setReview] = useState<SettingsReview | null>(null);
  const busy = useRef(false);

  const serverProbes = useMemo(() => probeFields(current), [current]);
  const serverProbeKey = useMemo(() => probeKey(serverProbes), [serverProbes]);
  const {
    values: panelValues,
    changed: panelChangedCount,
    conflicts,
  } = panelForm(current, panelDraft);
  const { rows: probeRows, customDisplay } = probeDraft ?? serverProbes;
  const probesDirty = !!probeDraft && probeKey(probeDraft) !== serverProbeKey;

  // An edit that is already present on the server should follow future reloads.
  useEffect(() => {
    if (!current) return;
    setPanelDraft((previous) => panelForm(current, previous).remaining);
    setProbeDraft((previous) =>
      previous && probeKey(previous) === serverProbeKey ? null : previous,
    );
  }, [current, serverProbeKey]);

  const candidate = panelOrigin(panelValues.origin, activeOrigin);
  const originChanged = !!current && candidate.origin !== current.public_origin;
  const panelDirty = panelChangedCount > 0 || originChanged;
  const originError = available && panelDirty ? candidate.error : '';
  const heartbeatError =
    available && panelDirty ? validateHeartbeatTimeout(panelValues.heartbeatTimeout) : '';
  const nameError = available && panelDirty && !panelValues.name.trim() ? '请填写面板名称。' : '';

  const selectedDisplayCount = probeRows.filter((row) => row.selected && row.target.trim()).length;
  const previewTargets = useMemo(() => {
    const filled = probeRows.filter((row) => row.target.trim());
    if (customDisplay) return filled.filter((row) => row.selected).slice(0, MAX_DISPLAY_TARGETS);
    return filled.slice(0, 3);
  }, [probeRows, customDisplay]);

  const writeDisabled = !admin || !available || Boolean(pending) || reloading;

  function updatePanelDraft(field: PanelField, value: string) {
    if (!current) return;
    setPanelDraft((prev) => editPanelField(prev, current, field, value));
  }

  function updateProbeDraft(nextRows: TCPProbeRow[], nextCustomDisplay = customDisplay) {
    if (!current) return;
    setProbeDraft((prev) =>
      editProbes(prev, serverProbeKey, { rows: nextRows, customDisplay: nextCustomDisplay }),
    );
  }

  async function handleReload() {
    if (busy.current) return;
    busy.current = true;
    setReloading(true);
    try {
      if (!(await context.reloadSettings())) return;
      dismiss('general-settings-error');
      toast({ type: 'success', title: '系统设置已重新读取' });
    } finally {
      busy.current = false;
      setReloading(false);
    }
  }

  async function persist(
    next: PanelSettings,
    action: SettingsAction,
    successTitle: string,
    successDescription?: string,
  ) {
    if (busy.current || !available) return false;
    // A full settings PUT also carries the saved origin. Never silently
    // migrate a legacy spelling while changing an unrelated preference.
    if (action !== 'panel') {
      const normalized = panelOrigin(next.public_origin, activeOrigin);
      if (normalized.origin && normalized.origin !== next.public_origin) {
        setReview({
          conflicts: [],
          origin: { from: activeOrigin, to: normalized.origin },
          save: () =>
            void persist(
              { ...next, public_origin: normalized.origin },
              action,
              successTitle,
              successDescription,
            ),
        });
        return false;
      }
    }
    busy.current = true;
    setPending(action);
    dismiss('general-settings-error');
    try {
      const saved = await saveSettings(context, next);
      context.updateSettings(saved);
      if (action === 'panel') setPanelDraft({});
      if (action === 'tcp_probe_targets') {
        dismiss('general-probe-removed');
        setProbeDraft(null);
      }
      toast({
        type: 'success',
        title: successTitle,
        description: successDescription,
      });
      return true;
    } catch (error) {
      const conflict = error instanceof ApiError && error.status === 409;
      toast({
        id: 'general-settings-error',
        type: 'error',
        title: conflict ? '设置已被其他操作更新' : '保存设置失败',
        description: conflict
          ? '你的当前输入已保留。请先重新读取最新配置，核对后再保存。'
          : error instanceof Error
            ? error.message
            : '保存未完成，请重试。',
        action: conflict ? { label: '重新读取', onClick: () => void handleReload() } : undefined,
      });
      return false;
    } finally {
      busy.current = false;
      setPending(null);
      setReview(null);
    }
  }

  function submitPanelSettings() {
    if (!current || !admin || !panelDirty || busy.current) return;
    const trimmedName = panelValues.name.trim();
    if (!trimmedName) {
      toast({ id: 'general-settings-error', type: 'error', title: '请填写面板名称' });
      return;
    }
    const originCheck = validatePublicOrigin(panelValues.origin, activeOrigin);
    if (originCheck) {
      toast({
        id: 'general-settings-error',
        type: 'error',
        title: '公开 Origin 无效',
        description: originCheck,
      });
      return;
    }
    const heartbeatCheck = validateHeartbeatTimeout(panelValues.heartbeatTimeout);
    if (heartbeatCheck) {
      toast({
        id: 'general-settings-error',
        type: 'error',
        title: '离线心跳超时无效',
        description: heartbeatCheck,
      });
      return;
    }
    const save = () =>
      void persist(
        {
          ...current,
          panel_name: trimmedName,
          public_origin: candidate.origin,
          heartbeat_timeout_seconds: Number(panelValues.heartbeatTimeout),
        },
        'panel',
        originChanged ? '公开 Origin 已更新' : '面板设置已保存',
        originChanged ? '请从新地址重新登录，并保留旧反向代理直至节点迁移完成。' : undefined,
      );
    if (originChanged || conflicts.length) {
      setReview({
        conflicts,
        origin: originChanged ? { from: activeOrigin, to: candidate.origin } : undefined,
        save,
      });
    } else save();
  }

  function submitProbeSettings() {
    if (!current || !probeDraft || !admin || !probesDirty || busy.current) return;
    let update: ReturnType<typeof probeUpdate>;
    try {
      update = probeUpdate(current, probeDraft);
    } catch (error) {
      toast({
        id: 'general-settings-error',
        type: 'error',
        title: '请检查探测目标',
        description: error instanceof Error ? error.message : '请核对输入后重试。',
      });
      return;
    }
    const { next, shown, conflicts } = update;
    const save = () =>
      void persist(
        next,
        'tcp_probe_targets',
        '全局探测目标已保存',
        `共 ${next.tcp_probe_targets.length} 个目标，节点列表将展示 ${shown} 个。`,
      );
    if (conflicts.length) setReview({ conflicts, save });
    else save();
  }

  function discardPanel() {
    setPanelDraft({});
    dismiss('general-settings-error');
    toast({ type: 'info', title: '已放弃面板设置更改' });
  }

  function discardProbes() {
    setProbeDraft(null);
    setProbeQuery('');
    dismiss('general-probe-removed');
    dismiss('general-settings-error');
    toast({ type: 'info', title: '已放弃探测目标更改' });
  }

  function handleRemoveProbe(removed: TCPProbeRow, index: number) {
    const label = removed.name || removed.target || `目标 ${index + 1}`;
    toast({
      id: 'general-probe-removed',
      type: 'info',
      title: `已移除目标「${label}」`,
      description: '保存前可随时撤销或放弃更改。',
      action: {
        label: '撤销移除',
        onClick: () => {
          setProbeDraft((prev) => {
            const fields = prev ?? serverProbes;
            if (fields.rows.some((item) => item.id === removed.id)) return prev;
            const restored = fields.rows.slice();
            restored.splice(Math.min(index, restored.length), 0, removed);
            return editProbes(prev, serverProbeKey, {
              rows: restored,
              customDisplay: fields.customDisplay,
            });
          });
          dismiss('general-probe-removed');
        },
      },
    });
  }

  return (
    <>
      <div className="min-w-0 max-w-7xl space-y-5">
        {!admin && available && (
          <div className="flex items-center gap-2.5 rounded-(--radius-control) border-[1px] border-border bg-surface px-4 py-3 text-(length:--text-xs) text-text-secondary">
            <Lock size={14} strokeWidth={1.75} aria-hidden="true" className="shrink-0" />
            <span>当前账号为只读权限，仅管理员可修改系统设置。</span>
          </div>
        )}

        <div className="grid min-w-0 max-w-3xl grid-cols-1 items-start gap-6 xl:max-w-none xl:grid-cols-[minmax(0,27rem)_minmax(0,1fr)]">
          {/* Left Column (Desktop) / First & Second Cards (Mobile) */}
          <div className="min-w-0 space-y-6">
            {/* Section 1: Panel Identity & Connection */}
            <section aria-labelledby={panelHeadingId} className="v-card">
              <div className="flex flex-wrap items-start justify-between gap-2">
                <div className="min-w-0">
                  <h2 id={panelHeadingId} className="v-card-title">
                    面板标识与连接
                  </h2>
                  <p className="v-card-description">
                    控制平面名称、对外访问 Origin 与节点离线判定阈值
                  </p>
                </div>
                {panelChangedCount > 0 && (
                  <Badge tone="warning" size="sm" dot pill className="tabular-nums">
                    已修改 {panelChangedCount} 项
                  </Badge>
                )}
              </div>

              <form
                noValidate
                aria-busy={pending === 'panel'}
                className="mt-5 space-y-5"
                onSubmit={(event) => {
                  event.preventDefault();
                  submitPanelSettings();
                }}
              >
                <fieldset disabled={!admin || !available} className="min-w-0 space-y-5">
                  <Input
                    label="面板名称"
                    placeholder={available ? '例如 Viorka 控制平面' : '尚未读取'}
                    readOnly={Boolean(pending)}
                    value={panelValues.name}
                    required
                    maxLength={128}
                    error={nameError || undefined}
                    onChange={(event) => updatePanelDraft('name', event.target.value)}
                  />

                  <div className="space-y-2.5">
                    <Input
                      label="公开 Origin"
                      placeholder={available ? 'https://panel.example.com' : '尚未读取'}
                      readOnly={Boolean(pending)}
                      value={panelValues.origin}
                      type="url"
                      inputMode="url"
                      autoCapitalize="none"
                      spellCheck={false}
                      className="font-mono"
                      required
                      error={originError || undefined}
                      description="浏览器与 Agent 共用，生产环境必须为 HTTPS 且不带路径。"
                      onChange={(event) => updatePanelDraft('origin', event.target.value)}
                    />

                    {originChanged && !originError && (
                      <div className="space-y-1.5 rounded-(--radius-control) border-[1px] border-warning bg-(--warning-muted) px-3.5 py-3 text-(length:--text-xs)">
                        <div className="flex items-center gap-1.5 font-medium text-(--status-warning-text)">
                          <AlertTriangle
                            size={14}
                            strokeWidth={1.75}
                            aria-hidden="true"
                            className="shrink-0"
                          />
                          <span>检测到访问地址变更，保存前将再次确认</span>
                        </div>
                        <p className="wrap-anywhere font-mono text-foreground">
                          {activeOrigin} → {candidate.origin}
                        </p>
                        <p className="text-text-secondary">
                          保存后需从新地址重新登录，并保留旧反向代理直至节点完成迁移。
                        </p>
                      </div>
                    )}
                  </div>

                  <div className="space-y-2.5">
                    <Input
                      label="离线心跳超时（秒）"
                      type="number"
                      inputMode="numeric"
                      min={60}
                      max={3600}
                      step={1}
                      required
                      className="tabular-nums"
                      placeholder={available ? '60' : '尚未读取'}
                      readOnly={Boolean(pending)}
                      value={panelValues.heartbeatTimeout}
                      error={heartbeatError || undefined}
                      description="默认 60 秒，可设置为 60 至 3600 秒。从最后一次心跳起计时。"
                      onChange={(event) => updatePanelDraft('heartbeatTimeout', event.target.value)}
                    />
                    {admin && (
                      <div
                        role="group"
                        aria-label="离线心跳超时快捷预设"
                        className="grid grid-cols-4 gap-1.5 sm:gap-2"
                      >
                        {HEARTBEAT_PRESETS.map((preset) => {
                          const selected =
                            available && Number(panelValues.heartbeatTimeout) === preset.value;
                          return (
                            <button
                              key={preset.value}
                              type="button"
                              disabled={writeDisabled}
                              aria-pressed={selected}
                              onClick={() =>
                                updatePanelDraft('heartbeatTimeout', String(preset.value))
                              }
                              className={`min-h-11 rounded-(--radius-control) border-[1px] px-2 py-1.5 text-center transition-colors disabled:cursor-not-allowed disabled:opacity-50 ${
                                selected
                                  ? 'border-accent bg-(--nav-selected) text-foreground'
                                  : 'border-border bg-surface text-text-secondary hover:bg-surface-muted hover:text-foreground'
                              }`}
                            >
                              <span className="block text-(length:--text-xs) font-medium tabular-nums">
                                {preset.label}
                              </span>
                              <span className="block truncate text-(length:--text-xs) text-text-secondary">
                                {preset.note}
                              </span>
                            </button>
                          );
                        })}
                      </div>
                    )}
                  </div>
                </fieldset>

                {admin && (
                  <div className="flex flex-wrap items-center justify-between gap-2.5 border-t-[1px] border-border pt-4">
                    <span className="text-(length:--text-xs) text-text-secondary">
                      {panelChangedCount > 0
                        ? '有未保存的面板配置更改'
                        : originChanged
                          ? '请核对公开 Origin'
                          : available
                            ? '面板配置已同步'
                            : '配置尚未读取'}
                    </span>
                    <div className="flex items-center gap-2">
                      {panelChangedCount > 0 && (
                        <Button
                          type="button"
                          variant="secondary"
                          size="sm"
                          disabled={Boolean(pending)}
                          onClick={discardPanel}
                        >
                          <Undo2 size={14} strokeWidth={1.75} aria-hidden="true" />
                          放弃更改
                        </Button>
                      )}
                      <Button
                        type="submit"
                        size="sm"
                        loading={pending === 'panel'}
                        disabled={
                          !panelDirty ||
                          writeDisabled ||
                          Boolean(nameError || originError || heartbeatError)
                        }
                      >
                        <Save size={14} strokeWidth={1.75} aria-hidden="true" />
                        {originChanged ? '核对并保存新地址' : '保存面板设置'}
                      </Button>
                    </div>
                  </div>
                )}
              </form>
            </section>

            {/* Section 2: Runtime & Sync Behavior (promoted above long probe list on mobile) */}
            <section aria-labelledby={behaviorHeadingId} className="v-card">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h2 id={behaviorHeadingId} className="v-card-title">
                  运行与同步行为
                </h2>
                <Badge size="sm" tone="neutral" pill>
                  切换即生效
                </Badge>
              </div>

              <div className="mt-4 divide-y-[1px] divide-border rounded-(--radius-control) border-[1px] border-border bg-surface">
                <div className="flex min-h-18 items-center justify-between gap-4 px-4 py-3.5">
                  <div className="min-w-0 space-y-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span
                        id={realtimeLabelId}
                        className="text-(length:--text-sm) font-medium text-foreground"
                      >
                        自动实时更新
                      </span>
                      {available && (
                        <Badge
                          size="sm"
                          pill
                          dot
                          tone={current?.realtime_updates ? 'success' : 'neutral'}
                        >
                          {current?.realtime_updates ? '实时推送' : '按需请求'}
                        </Badge>
                      )}
                    </div>
                    <p className="text-(length:--text-xs) text-text-secondary">
                      自动接收状态与指标更新；关闭后仍可查询和保存配置
                    </p>
                  </div>
                  <Switch
                    aria-labelledby={realtimeLabelId}
                    aria-label={available ? undefined : '自动实时更新，尚未读取'}
                    disabled={!admin || !available}
                    aria-disabled={writeDisabled}
                    aria-busy={pending === 'realtime_updates'}
                    checked={current?.realtime_updates ?? false}
                    onCheckedChange={(checked) =>
                      current &&
                      void persist(
                        { ...current, realtime_updates: checked },
                        'realtime_updates',
                        checked ? '已开启自动实时更新' : '已关闭自动实时更新',
                      )
                    }
                  />
                </div>

                <div className="flex items-center justify-between gap-4 border-t border-border-subtle px-4 py-3">
                  <div className="space-y-1">
                    <span className="font-medium">客户端订阅门户入口</span>
                    <p className="text-(length:--text-xs) text-text-secondary">
                      开启后客户端可打开成员门户，含令牌的地址可能保存在浏览器历史中。
                    </p>
                  </div>
                  <Switch
                    aria-label="客户端订阅门户入口"
                    disabled={writeDisabled}
                    checked={current?.subscription_portal_header ?? false}
                    onCheckedChange={(checked) =>
                      current &&
                      void persist(
                        { ...current, subscription_portal_header: checked },
                        'subscription_portal_header',
                        '已更新客户端门户入口',
                      )
                    }
                  />
                </div>
                <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-2.5 text-(length:--text-xs) text-text-secondary">
                  <span className="tabular-nums">
                    {available && current
                      ? `当前配置版本 Rev ${current.revision}`
                      : '配置状态尚未读取'}
                  </span>
                  <RefreshButton
                    label="重新读取系统设置"
                    variant="ghost"
                    size="sm"
                    loading={reloading}
                    disabled={Boolean(pending) || reloading}
                    onClick={handleReload}
                  />
                </div>
              </div>
            </section>
          </div>

          <div className="min-w-0 space-y-6">
            <ProbeConcurrencySettings
              current={current}
              admin={admin}
              disabled={writeDisabled}
              saving={pending === 'tcp_probe_concurrency'}
              onSave={(next) => persist(next, 'tcp_probe_concurrency', '探测并发设置已保存')}
            />
            <section aria-labelledby={probeHeadingId} className="v-card">
              <div className="flex flex-wrap items-start justify-between gap-2">
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-2">
                    <h2 id={probeHeadingId} className="v-card-title">
                      全局延迟探测目标
                    </h2>
                    <Badge size="sm" tone="neutral" pill className="tabular-nums">
                      {probeRows.length} / {MAX_TCP_PROBE_TARGETS}
                    </Badge>
                  </div>
                  <p className="v-card-description">
                    由开启「使用全局配置」的节点自动继承，最多 30 个目标，填写域名或 IP，可附 TCP
                    端口。
                  </p>
                </div>
                {probesDirty && (
                  <Badge tone="warning" size="sm" dot pill>
                    有未保存更改
                  </Badge>
                )}
              </div>

              <form
                className="mt-5 space-y-4"
                aria-busy={pending === 'tcp_probe_targets'}
                onSubmit={(event) => {
                  event.preventDefault();
                  submitProbeSettings();
                }}
              >
                {/* List Display Rules + Live Preview */}
                <div className="divide-y-[1px] divide-border rounded-(--radius-control) border-[1px] border-border bg-surface-muted/40">
                  <div className="flex flex-col gap-3 p-3.5 sm:flex-row sm:items-center sm:justify-between">
                    <div className="min-w-0 space-y-0.5">
                      <div className="text-(length:--text-xs) font-medium text-foreground">
                        节点列表展示规则
                      </div>
                      <p className="text-(length:--text-xs) text-text-secondary">
                        {customDisplay
                          ? `手动勾选要在节点列表展示的目标（已选 ${selectedDisplayCount} / ${MAX_DISPLAY_TARGETS}，全不选则隐藏）。详情展示全部。`
                          : '按各节点的目标顺序自动展示前 3 个。节点详情始终展示全部目标。'}
                      </p>
                    </div>
                    <fieldset disabled={writeDisabled} className="max-w-full shrink-0">
                      <legend className="sr-only">列表展示目标</legend>
                      <SegmentedControl
                        label="列表展示目标"
                        options={[
                          { value: 'auto', label: '显示前 3 个' },
                          {
                            value: 'custom',
                            label: '手动选择',
                            accessory: customDisplay ? (
                              <span className="ml-1 text-(length:--text-xs) tabular-nums">
                                {selectedDisplayCount}/{MAX_DISPLAY_TARGETS}
                              </span>
                            ) : undefined,
                          },
                        ]}
                        value={customDisplay ? 'custom' : 'auto'}
                        onValueChange={(mode) => {
                          if (writeDisabled) return;
                          const nextCustom = mode === 'custom';
                          if (nextCustom) {
                            const hasAny = probeRows.some(
                              (row) => row.selected && row.target.trim(),
                            );
                            const nextRows = hasAny
                              ? probeRows
                              : probeRows.map((row) => {
                                  const first = probeRows
                                    .filter((item) => item.target.trim())
                                    .slice(0, 3);
                                  return { ...row, selected: first.includes(row) };
                                });
                            updateProbeDraft(nextRows, true);
                          } else {
                            updateProbeDraft(probeRows, false);
                          }
                        }}
                      />
                    </fieldset>
                  </div>

                  <div className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5">
                    <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                      <span className="shrink-0 text-(length:--text-xs) text-text-secondary">
                        列表预览
                      </span>
                      {previewTargets.length > 0 ? (
                        previewTargets.map((item) => (
                          <Badge
                            key={item.id}
                            size="sm"
                            tone="neutral"
                            className="max-w-44 truncate"
                          >
                            {item.name || item.target}
                          </Badge>
                        ))
                      ) : (
                        <span className="text-(length:--text-xs) text-text-muted">
                          节点列表不展示线路条
                        </span>
                      )}
                    </div>
                    {customDisplay && admin && available && (
                      <div className="flex shrink-0 items-center gap-1">
                        <Button
                          type="button"
                          variant="ghost"
                          size="sm"
                          disabled={writeDisabled || probeRows.length === 0}
                          onClick={() => {
                            const firstThree = probeRows
                              .filter((item) => item.target.trim())
                              .slice(0, 3);
                            updateProbeDraft(
                              probeRows.map((row) => ({
                                ...row,
                                selected: firstThree.includes(row),
                              })),
                              true,
                            );
                          }}
                        >
                          选前 3 个
                        </Button>
                        <Button
                          type="button"
                          variant="ghost"
                          size="sm"
                          disabled={writeDisabled || selectedDisplayCount === 0}
                          onClick={() =>
                            updateProbeDraft(
                              probeRows.map((row) => ({ ...row, selected: false })),
                              true,
                            )
                          }
                        >
                          清空勾选
                        </Button>
                      </div>
                    )}
                  </div>
                </div>

                {probeRows.length >= 6 && (
                  <FilterSearch
                    compactPlaceholder="目标名称或地址"
                    label="筛选探测目标"
                    hideLabel
                    value={probeQuery}
                    onValueChange={setProbeQuery}
                    placeholder={`按名称或地址筛选（共 ${probeRows.length} 个目标）`}
                  />
                )}

                <TCPProbeFields
                  chooseDisplay={customDisplay}
                  rows={probeRows}
                  disabled={writeDisabled}
                  searchQuery={probeQuery}
                  onClearSearch={() => setProbeQuery('')}
                  onChange={(rows) => updateProbeDraft(rows)}
                  onRemove={handleRemoveProbe}
                />

                {admin && (
                  <div className="flex flex-wrap items-center justify-between gap-2.5 border-t-[1px] border-border pt-4">
                    <span className="text-(length:--text-xs) text-text-secondary">
                      {probesDirty
                        ? '有未保存的探测目标更改'
                        : available
                          ? '全局探测目标已同步'
                          : '配置尚未读取'}
                    </span>
                    <div className="flex items-center gap-2">
                      {probesDirty && (
                        <Button
                          type="button"
                          variant="secondary"
                          size="sm"
                          disabled={Boolean(pending)}
                          onClick={discardProbes}
                        >
                          <Undo2 size={14} strokeWidth={1.75} aria-hidden="true" />
                          放弃更改
                        </Button>
                      )}
                      <Button
                        type="submit"
                        size="sm"
                        disabled={!probesDirty || writeDisabled}
                        loading={pending === 'tcp_probe_targets'}
                      >
                        <Save size={14} strokeWidth={1.75} aria-hidden="true" />
                        保存全局目标
                      </Button>
                    </div>
                  </div>
                )}
              </form>
            </section>

            {/* Mobile / Tablet Sticky Dirty Save Bar for Long Probe Lists (clears MobileDock) */}
            {admin && available && probesDirty && probeRows.length >= 5 && (
              <aside
                aria-label="探测目标未保存提示"
                className="sticky max-lg:[@media(height<30rem)]:static bottom-[calc(var(--mobile-dock-offset,0px)+0.75rem)] z-20 flex flex-wrap items-center justify-between gap-3 rounded-(--radius-surface) border-[1px] border-border bg-surface-raised px-4 py-3 shadow-(--shadow-floating) lg:bottom-4 xl:hidden"
              >
                <div className="flex min-w-0 items-center gap-2">
                  <span className="size-2 shrink-0 rounded-full bg-warning" aria-hidden="true" />
                  <span className="truncate text-(length:--text-sm) font-medium text-foreground">
                    探测目标有未保存更改
                  </span>
                </div>
                <div className="flex shrink-0 items-center gap-2">
                  <Button
                    type="button"
                    variant="secondary"
                    size="sm"
                    disabled={Boolean(pending)}
                    onClick={discardProbes}
                  >
                    <Undo2 size={14} strokeWidth={1.75} aria-hidden="true" />
                    放弃
                  </Button>
                  <Button
                    type="button"
                    size="sm"
                    loading={pending === 'tcp_probe_targets'}
                    disabled={writeDisabled}
                    onClick={submitProbeSettings}
                  >
                    <Save size={14} strokeWidth={1.75} aria-hidden="true" />
                    保存目标
                  </Button>
                </div>
              </aside>
            )}
          </div>
        </div>
      </div>

      <Dialog
        open={!!review}
        onOpenChange={(open) => {
          if (!open && !busy.current) setReview(null);
        }}
      >
        <DialogContent
          title={review?.conflicts.length ? '覆盖其他操作的更改？' : '更改公开 Origin？'}
          description={[
            review?.conflicts.length
              ? '以下设置也已被其他操作修改。保存将用你的输入覆盖当前值。'
              : '',
            review?.origin
              ? '保存后从新地址登录。支持迁移的 Agent 将自动重连。请保留旧地址的证书和反向代理，直到节点列表显示迁移完成。'
              : '',
          ].join('')}
          footer={
            <>
              <DialogClose asChild>
                <Button type="button" variant="secondary" disabled={Boolean(pending)}>
                  取消
                </Button>
              </DialogClose>
              <Button
                type="button"
                variant="danger"
                loading={Boolean(pending)}
                onClick={review?.save}
              >
                <Save size={16} strokeWidth={1.75} aria-hidden="true" />
                {review?.conflicts.length ? '覆盖并保存' : '保存新地址'}
              </Button>
            </>
          }
        >
          <div className="space-y-4 text-(length:--text-sm)">
            {review?.conflicts.map(({ label, saved, local }) => (
              <div key={label} className="space-y-2">
                <h3 className="font-medium">{label}</h3>
                <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-2 tabular-nums">
                  <dt className="text-text-secondary">当前值</dt>
                  <dd className="wrap-anywhere whitespace-pre-wrap">{saved}</dd>
                  <dt className="text-text-secondary">你的输入</dt>
                  <dd className="wrap-anywhere whitespace-pre-wrap">{local}</dd>
                </dl>
              </div>
            ))}
            {review?.origin && (
              <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-2">
                <dt className="text-text-secondary">当前生效</dt>
                <dd className="wrap-anywhere font-mono">{review.origin.from}</dd>
                <dt className="text-text-secondary">变更目标</dt>
                <dd className="wrap-anywhere font-mono">{review.origin.to}</dd>
              </dl>
            )}
          </div>
        </DialogContent>
      </Dialog>
    </>
  );
}
