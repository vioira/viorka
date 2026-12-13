import { AlertTriangle, Lock, Save, Undo2 } from 'lucide-react';
import { useId, useMemo, useRef, useState } from 'react';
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
import TCPProbeFields, {
  probeAddress,
  type TCPProbeRow,
  tcpProbeConfig,
  tcpProbeRows,
} from '@/components/tcp-probe-fields';
import type { PanelContext } from '@/layouts/PanelContext';
import ProbeConcurrencySettings from './ProbeConcurrencySettings';

type SettingsAction =
  | 'panel'
  | 'tcp_probe_targets'
  | 'tcp_probe_concurrency'
  | 'realtime_updates'
  | 'subscription_portal_header';

type PanelDraft = {
  name: string;
  origin: string;
  heartbeatTimeout: string;
};

type ProbeDraft = {
  rows: TCPProbeRow[];
  customDisplay: boolean;
  revision: number;
};

const HEARTBEAT_PRESETS = [
  { value: 60, label: '60s', note: '默认' },
  { value: 120, label: '120s', note: '常规' },
  { value: 300, label: '300s', note: '宽松' },
  { value: 600, label: '600s', note: '慢链路' },
] as const;

const MAX_DISPLAY_TARGETS = 8;

export function validatePublicOrigin(value: string, activeOrigin = ''): string {
  const trimmed = value.trim();
  if (!trimmed) return '请填写公开 Origin。';
  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return '请输入合法地址，例如 https://panel.example.com。';
  }
  if (!parsed.host || parsed.username || parsed.password) {
    return '公开 Origin 不能包含认证信息。';
  }
  if (parsed.pathname !== '/' || parsed.search || parsed.hash || trimmed.endsWith('/')) {
    return '公开 Origin 不能包含路径、末尾斜杠或查询参数。';
  }
  if (activeOrigin.startsWith('https://') && parsed.protocol !== 'https:') {
    return '当前已启用 HTTPS，公开 Origin 必须保持使用 HTTPS。';
  }
  const host = parsed.hostname.replace(/^\[|\]$/g, '');
  const isLoopback = host === 'localhost' || host === '127.0.0.1' || host === '::1';
  if (parsed.protocol !== 'https:' && !(parsed.protocol === 'http:' && isLoopback)) {
    return '生产环境必须使用 HTTPS，仅本地回环地址允许 HTTP。';
  }
  return '';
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

function serializeProbeState(rows: TCPProbeRow[], customDisplay: boolean): string {
  return JSON.stringify({
    customDisplay,
    rows: rows.map((row) => ({
      name: row.name,
      target: row.target,
      selected: customDisplay ? row.selected : false,
    })),
  });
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

  const [panelDraft, setPanelDraft] = useState<PanelDraft | null>(null);
  const [probeDraft, setProbeDraft] = useState<ProbeDraft | null>(null);
  const [probeQuery, setProbeQuery] = useState('');
  const [pending, setPending] = useState<SettingsAction | null>(null);
  const [reloading, setReloading] = useState(false);
  const [confirmOrigin, setConfirmOrigin] = useState(false);
  const busy = useRef(false);

  const serverProbeRows = useMemo(
    () =>
      tcpProbeRows(
        current?.tcp_probe_targets,
        current?.tcp_probe_names,
        current?.tcp_probe_display_targets,
      ),
    [current?.tcp_probe_targets, current?.tcp_probe_names, current?.tcp_probe_display_targets],
  );
  const serverCustomDisplay = current?.tcp_probe_display_targets != null;

  const panelValues: PanelDraft = panelDraft ?? {
    name: current?.panel_name ?? '',
    origin: current?.public_origin ?? '',
    heartbeatTimeout: current ? String(current.heartbeat_timeout_seconds) : '',
  };

  const probeRows = probeDraft?.rows ?? serverProbeRows;
  const customDisplay = probeDraft?.customDisplay ?? serverCustomDisplay;

  const panelChangedCount = useMemo(() => {
    if (!current || !panelDraft) return 0;
    let count = 0;
    if (panelDraft.name !== current.panel_name) count += 1;
    if (panelDraft.origin !== current.public_origin) count += 1;
    if (panelDraft.heartbeatTimeout !== String(current.heartbeat_timeout_seconds)) count += 1;
    return count;
  }, [current, panelDraft]);
  const panelDirty = panelChangedCount > 0;

  const probesDirty = useMemo(() => {
    if (!current || !probeDraft) return false;
    return (
      serializeProbeState(probeDraft.rows, probeDraft.customDisplay) !==
      serializeProbeState(serverProbeRows, serverCustomDisplay)
    );
  }, [current, probeDraft, serverProbeRows, serverCustomDisplay]);

  const trimmedOrigin = panelValues.origin.trim();
  const originError =
    available && panelDirty ? validatePublicOrigin(panelValues.origin, activeOrigin) : '';
  const heartbeatError =
    available && panelDirty ? validateHeartbeatTimeout(panelValues.heartbeatTimeout) : '';
  const nameError = available && panelDirty && !panelValues.name.trim() ? '请填写面板名称。' : '';
  const originChanged =
    available && Boolean(current) && trimmedOrigin !== (current?.public_origin ?? '');

  const selectedDisplayCount = probeRows.filter((row) => row.selected && row.target.trim()).length;
  const previewTargets = useMemo(() => {
    const filled = probeRows.filter((row) => row.target.trim());
    if (customDisplay) return filled.filter((row) => row.selected).slice(0, MAX_DISPLAY_TARGETS);
    return filled.slice(0, 3);
  }, [probeRows, customDisplay]);

  const writeDisabled = !admin || !available || Boolean(pending);

  function updatePanelDraft(patch: Partial<PanelDraft>) {
    if (!current) return;
    const next: PanelDraft = {
      name: patch.name ?? panelValues.name,
      origin: patch.origin ?? panelValues.origin,
      heartbeatTimeout: patch.heartbeatTimeout ?? panelValues.heartbeatTimeout,
    };
    const unchanged =
      next.name === current.panel_name &&
      next.origin === current.public_origin &&
      next.heartbeatTimeout === String(current.heartbeat_timeout_seconds);
    setPanelDraft(unchanged ? null : next);
  }

  function updateProbeDraft(nextRows: TCPProbeRow[], nextCustomDisplay = customDisplay) {
    if (!current) return;
    setProbeDraft((prev) => ({
      rows: nextRows,
      customDisplay: nextCustomDisplay,
      revision: prev?.revision ?? current.revision,
    }));
  }

  async function handleReload() {
    if (reloading || busy.current) return;
    setReloading(true);
    try {
      await context.reloadSettings();
      dismiss('general-settings-error');
      toast({ type: 'success', title: '系统设置已重新读取' });
    } finally {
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
    busy.current = true;
    setPending(action);
    dismiss('general-settings-error');
    try {
      const saved = await saveSettings(context, next);
      context.updateSettings(saved);
      if (action === 'panel') {
        setPanelDraft(null);
        setConfirmOrigin(false);
        setProbeDraft((prev) => (prev ? { ...prev, revision: saved.settings.revision } : null));
      } else if (action === 'tcp_probe_targets') {
        setProbeDraft(null);
      } else {
        setProbeDraft((prev) => (prev ? { ...prev, revision: saved.settings.revision } : null));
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
    }
  }

  function submitPanelSettings(confirmedOrigin = false) {
    if (!current || !admin || !available || busy.current) return;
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
    if (!confirmedOrigin && trimmedOrigin !== current.public_origin) {
      setConfirmOrigin(true);
      return;
    }
    void persist(
      {
        ...current,
        panel_name: trimmedName,
        public_origin: trimmedOrigin,
        heartbeat_timeout_seconds: Number(panelValues.heartbeatTimeout),
      },
      'panel',
      confirmedOrigin ? '公开 Origin 已更新' : '面板设置已保存',
      confirmedOrigin ? '请从新地址重新登录，并保留旧反向代理直至节点迁移完成。' : undefined,
    );
  }

  function submitProbeSettings() {
    if (!current || !admin || !available || busy.current) return;
    let config: ReturnType<typeof tcpProbeConfig>;
    try {
      config = tcpProbeConfig(probeRows);
    } catch (error) {
      toast({
        id: 'general-settings-error',
        type: 'error',
        title: '请检查探测目标',
        description: error instanceof Error ? error.message : '请核对输入后重试。',
      });
      return;
    }
    const displayTargets = customDisplay
      ? probeRows.filter((row) => row.selected && row.target.trim()).map(probeAddress)
      : null;
    const shownCount = customDisplay
      ? (displayTargets?.length ?? 0)
      : Math.min(config.targets.length, 3);
    void persist(
      {
        ...current,
        revision: probeDraft?.revision ?? current.revision,
        tcp_probe_targets: config.targets,
        tcp_probe_names: config.names,
        tcp_probe_display_targets: displayTargets,
      },
      'tcp_probe_targets',
      '全局探测目标已保存',
      `共 ${config.targets.length} 个目标，节点列表将展示 ${shownCount} 个。`,
    );
  }

  function discardPanel() {
    setPanelDraft(null);
    dismiss('general-settings-error');
    toast({ type: 'info', title: '已放弃面板设置更改' });
  }

  function discardProbes() {
    setProbeDraft(null);
    setProbeQuery('');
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
            if (!current) return prev;
            const baseRows = prev?.rows ?? serverProbeRows;
            if (baseRows.some((item) => item.id === removed.id)) return prev;
            const restored = baseRows.slice();
            restored.splice(Math.min(index, restored.length), 0, removed);
            return {
              rows: restored,
              customDisplay: prev?.customDisplay ?? serverCustomDisplay,
              revision: prev?.revision ?? current.revision,
            };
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
                {panelDirty && (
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
                  submitPanelSettings(false);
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
                    onChange={(event) => updatePanelDraft({ name: event.target.value })}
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
                      onChange={(event) => updatePanelDraft({ origin: event.target.value })}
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
                          {activeOrigin} → {trimmedOrigin}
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
                      onChange={(event) =>
                        updatePanelDraft({ heartbeatTimeout: event.target.value })
                      }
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
                                updatePanelDraft({ heartbeatTimeout: String(preset.value) })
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
                      {panelDirty
                        ? '有未保存的面板配置更改'
                        : available
                          ? '面板配置已同步'
                          : '配置尚未读取'}
                    </span>
                    <div className="flex items-center gap-2">
                      {panelDirty && (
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
                    onClick={() => void handleReload()}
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

      <Dialog open={confirmOrigin} onOpenChange={setConfirmOrigin}>
        <DialogContent
          title="更改公开 Origin？"
          description="保存后从新地址登录。支持迁移的 Agent 将自动重连。请保留旧地址的证书和反向代理，直到节点列表显示迁移完成。"
          footer={
            <>
              <DialogClose asChild>
                <Button type="button" variant="secondary" disabled={pending === 'panel'}>
                  取消
                </Button>
              </DialogClose>
              <Button
                type="button"
                loading={pending === 'panel'}
                onClick={() => submitPanelSettings(true)}
              >
                <Save size={16} strokeWidth={1.75} aria-hidden="true" />
                保存新地址
              </Button>
            </>
          }
        >
          <div className="divide-y-[1px] divide-border rounded-(--radius-control) border-[1px] border-border bg-surface-muted/50 text-(length:--text-xs)">
            <div className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5">
              <span className="text-text-secondary">当前生效</span>
              <span className="wrap-anywhere font-mono text-foreground">{activeOrigin}</span>
            </div>
            <div className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5">
              <span className="text-text-secondary">变更目标</span>
              <span className="wrap-anywhere font-mono font-medium text-accent">
                {trimmedOrigin}
              </span>
            </div>
          </div>
        </DialogContent>
      </Dialog>
    </>
  );
}
