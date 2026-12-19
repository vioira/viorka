import { ArrowUpRight, Download } from 'lucide-react';
import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { Link } from 'react-router';
import {
  type AgentRelease,
  type AgentUpdateStatus,
  readAgentUpdate,
  saveAgentPolicy,
  saveAgentProxy,
  submitAgentUpdate,
} from '@/api/agent-updates';
import type { Session } from '@/api/auth';
import { taskStates } from '@/api/node-tasks';
import type { NodeRecord } from '@/api/nodes';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogClose, DialogContent, DialogTrigger } from '@/components/arc/dialog/dialog';
import { Switch } from '@/components/arc/switch/switch';
import InitialSkeleton from '@/components/initial-skeleton';
import { RefreshButton } from '@/components/refresh-button';
import { builtInGitHubProxy, GitHubProxyFields } from '@/components/registration/GitHubProxyFields';
import { normalizeGitHubProxy } from '@/components/registration/install-script';
import { useServerEvent } from '@/hooks/realtime';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import { formatSoftwareVersion } from '@/utils/software-version';
import { taskNote } from '@/views/tasks/task-display';

const localUpdatePlatforms = new Map([
  ['freebsd', 'FreeBSD'],
  ['darwin', 'macOS'],
  ['windows', 'Windows'],
]);

export function agentUpdateControls(
  status: AgentUpdateStatus | undefined,
  admin: boolean,
  proxyDirty: boolean,
  loadFailed: boolean,
) {
  if (!status) {
    return {
      autoDisabled: true,
      manualDisabled: true,
      autoHint: loadFailed ? '自动更新设置未知。' : '正在读取自动更新设置。',
      manualHint: loadFailed ? '无法确认更新能力，请刷新状态。' : '正在检查可用版本。',
    };
  }

  // Delivery is an extension of signed updates. Changing the proxy cannot
  // enable updates on a probe that advertises neither capability.
  const proxyUnsupported = status.capable && !!status.proxy && !status.delivery_capable;
  const blocked = !status.capable || proxyDirty || proxyUnsupported;
  const autoDisabled = !admin || (!status.auto_update && blocked);
  const manualDisabled =
    !admin || blocked || !status.online || !status.available || !!status.active_task;
  let autoHint = '发现新的稳定版后，节点在线时自动升级。';
  if (!admin) autoHint = '仅管理员可调整自动更新。';
  else if (status.auto_update && (!status.capable || proxyUnsupported))
    autoHint = '自动更新已暂停，仍可关闭此设置。';
  else if (!status.capable)
    autoHint = status.online ? '当前安装不支持面板自动更新。' : '节点重连后可确认自动更新能力。';
  else if (proxyDirty) autoHint = '请先保存下载方式。';
  else if (proxyUnsupported) autoHint = '当前更新监管程序不支持通过代理下载。';

  let manualHint = '暂未确认可用更新。';
  if (status.active_task) manualHint = '已有更新任务，可在任务详情查看进度。';
  else if (!status.online) manualHint = '节点离线，请等待 Agent 重连后再检查。';
  else if (!status.capable)
    manualHint = '当前安装不支持面板升级。请在节点上使用新版官方安装器原地升级，无需重新注册。';
  else if (proxyDirty) manualHint = '请先保存下载方式，再提交更新。';
  else if (proxyUnsupported)
    manualHint =
      '更新监管程序不支持代理。请改用直连，或在节点上用官方安装器带 --github-proxy 参数原地升级。';
  else if (status.available)
    manualHint = admin
      ? '更新期间管理连接会短暂中断，已有代理服务不受影响。'
      : '请联系管理员升级 Agent。';
  else if (
    status.target &&
    formatSoftwareVersion(status.current_version) === formatSoftwareVersion(status.target.version)
  )
    manualHint = '已运行最新稳定版。';
  return { autoDisabled, manualDisabled, autoHint, manualHint };
}

export function AgentUpdates({
  node,
  session,
}: {
  node: Pick<NodeRecord, 'id' | 'name' | 'os' | 'agent_version'>;
  session: Session;
}) {
  const native = localUpdatePlatforms.get(node.os);
  if (!native) {
    return <ManagedAgentUpdates id={node.id} name={node.name || node.id} session={session} />;
  }

  const windows = node.os === 'windows';
  return (
    <section aria-labelledby="agent-updates-heading" className="space-y-3">
      <h2
        id="agent-updates-heading"
        className="text-(length:--text-base) font-medium text-foreground"
      >
        Agent 版本与更新
      </h2>
      <div className="space-y-2 rounded-(--radius-surface) border-[1px] border-border bg-surface p-4 sm:px-5">
        <p className="text-(length:--text-sm)">
          当前版本{' '}
          <span className="wrap-anywhere font-mono tabular-nums">
            {formatSoftwareVersion(node.agent_version) || '尚未上报'}
          </span>
        </p>
        <p className="text-(length:--text-sm) text-text-secondary">
          {native} 探针仅支持本地升级。下载并核验官方安装脚本后，
          {windows ? '在 64 位 PowerShell 中以管理员身份运行' : '在终端以 root 身份运行'}{' '}
          <code className="wrap-anywhere">
            {windows ? '.\\install.ps1 install' : 'sh install.sh install'}
          </code>
          ，无需注册令牌。
        </p>
      </div>
    </section>
  );
}

function ManagedAgentUpdates({
  id,
  name,
  session,
}: {
  id: string;
  name: string;
  session: Session;
}) {
  const autoUpdateTitleId = useId();
  const autoUpdateHintId = useId();
  const manualHintId = useId();
  const [status, setStatus] = useState<AgentUpdateStatus>();
  const [busy, setBusy] = useState(false);
  const [proxyDraft, setProxyDraft] = useState<{ choice: string; custom: string }>();
  const savedProxy = status?.proxy ?? '';
  const choice =
    proxyDraft?.choice ??
    (savedProxy === builtInGitHubProxy ? savedProxy : savedProxy ? 'custom' : 'direct');
  const custom = proxyDraft?.custom ?? (savedProxy !== builtInGitHubProxy ? savedProxy : '');
  const proxyValue =
    choice === 'custom' ? normalizeGitHubProxy(custom.trim()) : choice === 'direct' ? '' : choice;
  const invalidProxy = choice === 'custom' && !proxyValue;
  const proxyDirty = !!proxyDraft && (proxyValue !== savedProxy || invalidProxy);
  const canSaveProxy = !!status && !busy && proxyDirty && !invalidProxy;
  const [confirmed, setConfirmed] = useState<AgentRelease>();
  const request = useRef<AbortController | null>(null);
  const [error, report] = useToastFeedback('error', `agent-update-${id}`);
  const [, notify] = useToastFeedback('success');

  const reload = useCallback(async () => {
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    try {
      const result = await readAgentUpdate(id, controller.signal);
      if (!controller.signal.aborted) {
        setStatus(result);
        setConfirmed((current) =>
          current &&
          result.online &&
          result.available &&
          !result.active_task &&
          current.version === result.target?.version &&
          current.sha256 === result.target.sha256
            ? current
            : undefined,
        );
        report('');
      }
    } catch (error) {
      if (!controller.signal.aborted)
        report(error instanceof Error ? error.message : '读取更新状态失败，请刷新重试。');
    }
  }, [id, report]);

  useEffect(() => {
    void reload();
    return () => request.current?.abort();
  }, [reload]);

  useServerEvent(
    (event) => {
      if (
        event.type === 'ready' ||
        (event.type === 'change' &&
          ['node', 'tasks'].includes(event.change.kind) &&
          (!event.change.node_id || event.change.node_id === id))
      )
        void reload();
    },
    [
      { kind: 'tasks', node_id: id },
      { kind: 'node', node_id: id },
    ],
  );

  const change = async (enabled: boolean) => {
    setBusy(true);
    try {
      const result = await saveAgentPolicy(id, enabled, session.csrf_token);
      request.current?.abort();
      setStatus(result);
      notify(enabled ? '已开启自动更新' : '已关闭自动更新');
    } catch (error) {
      report(error instanceof Error ? error.message : '保存自动更新设置失败，请重试。');
    } finally {
      setBusy(false);
    }
  };

  const submit = async () => {
    if (!confirmed) return;
    setBusy(true);
    try {
      await submitAgentUpdate(id, confirmed, session.csrf_token);
      setConfirmed(undefined);
      notify('已提交 Agent 更新任务');
      await reload();
    } catch (error) {
      report(error instanceof Error ? error.message : '提交更新失败，请刷新重试。');
    } finally {
      setBusy(false);
    }
  };

  const saveProxy = async (value: string) => {
    setBusy(true);
    try {
      const saved = await saveAgentProxy(id, value, session.csrf_token);
      request.current?.abort();
      setStatus(saved);
      setProxyDraft(undefined);
      notify('已保存此节点的更新下载方式');
    } catch (error) {
      report(error instanceof Error ? error.message : '保存下载方式失败，请重试。');
    } finally {
      setBusy(false);
    }
  };
  const admin = session.user.role === 'admin';
  const controls = agentUpdateControls(status, admin, proxyDirty, !!error);

  return (
    <section aria-labelledby="agent-updates-heading" className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2
          id="agent-updates-heading"
          className="text-(length:--text-base) font-medium text-foreground"
        >
          Agent 版本与更新
        </h2>
        <RefreshButton label="刷新状态" variant="ghost" size="sm" onClick={() => void reload()} />
      </div>

      <div className="divide-y-[1px] divide-border rounded-(--radius-surface) border-[1px] border-border bg-surface">
        {/* Row 1: Version Summary */}
        {!status && !error ? (
          <InitialSkeleton label="正在读取 Agent 更新状态" lines={2} className="p-4 sm:px-5" />
        ) : (
          <dl className="grid grid-cols-1 gap-4 p-4 sm:grid-cols-3 sm:px-5">
            <div className="space-y-0.5">
              <dt className="text-(length:--text-xs) text-text-secondary">当前版本</dt>
              <dd className="font-mono text-(length:--text-sm) font-medium text-foreground tabular-nums">
                {formatSoftwareVersion(status?.current_version) || '未知'}
              </dd>
            </div>
            <div className="space-y-0.5">
              <dt className="text-(length:--text-xs) text-text-secondary">最新稳定版</dt>
              <dd className="flex flex-wrap items-center gap-2">
                <span className="font-mono text-(length:--text-sm) font-medium text-foreground tabular-nums">
                  {status
                    ? formatSoftwareVersion(status.target?.version) || '暂无可用版本'
                    : '未知'}
                </span>
                {status?.available && (
                  <Badge tone="neutral" size="md" pill>
                    可更新
                  </Badge>
                )}
              </dd>
            </div>
            <div className="space-y-0.5">
              <dt className="text-(length:--text-xs) text-text-secondary">上次检查</dt>
              <dd className="text-(length:--text-sm) text-text-secondary tabular-nums">
                {status?.checked_at ? new Date(status.checked_at).toLocaleString('zh-CN') : '未知'}
              </dd>
            </div>
          </dl>
        )}

        {admin ? (
          <div className="flex flex-wrap items-end gap-3 p-4 sm:px-5 [&_button:enabled]:border-text-muted! [&_input:not(:focus):not([aria-invalid=true])]:border-text-muted!">
            <div className="grid min-w-0 flex-1 basis-56 gap-2">
              <GitHubProxyFields
                update
                choice={status ? choice : ''}
                custom={custom}
                disabled={!status || busy}
                onChoice={(next) => setProxyDraft({ choice: next, custom })}
                onCustom={(next) => setProxyDraft({ choice, custom: next })}
                onSave={() => {
                  if (canSaveProxy) void saveProxy(proxyValue);
                }}
              />
            </div>
            <Button
              type="button"
              variant="secondary"
              disabled={!canSaveProxy}
              onClick={() => saveProxy(proxyValue)}
            >
              保存下载方式
            </Button>
          </div>
        ) : (
          <div className="wrap-anywhere p-4 text-(length:--text-sm) sm:px-5">
            Agent 与引擎下载代理　{status ? status.proxy || '直连 GitHub' : '未知'}
          </div>
        )}
        {status?.recent && (
          <div className="space-y-1 p-4 text-(length:--text-sm) sm:px-5">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
              <span className="font-medium">最近一次更新</span>
              <span>
                {formatSoftwareVersion(status.recent.version)}　
                {status.recent.error_code === 'update_result_unknown'
                  ? '结果待确认'
                  : taskStates[status.recent.state]}
              </span>
              <time
                className="text-text-secondary tabular-nums"
                dateTime={status.recent.updated_at}
              >
                {new Date(status.recent.updated_at).toLocaleString('zh-CN')}
              </time>
              <Link
                className="text-foreground underline underline-offset-2"
                to={`/operations/tasks?task=${encodeURIComponent(status.recent.id)}`}
              >
                查看任务详情
              </Link>
            </div>
            {status.recent.state === 'failed' && (
              <p className="text-text-secondary">{taskNote(status.recent)}</p>
            )}
          </div>
        )}
        {/* Row 2: Auto Update Policy */}
        <div className="flex flex-wrap items-center justify-between gap-4 p-4 sm:px-5">
          <div className="min-w-0 flex-1 space-y-0.5">
            <div
              id={autoUpdateTitleId}
              className="text-(length:--text-sm) font-medium text-foreground"
            >
              自动更新 Agent
            </div>
            <p id={autoUpdateHintId} className="text-(length:--text-xs) text-text-secondary">
              {controls.autoHint}
            </p>
          </div>
          <Switch
            className="enabled:data-[state=unchecked]:[&>span]:ring-1 enabled:data-[state=unchecked]:[&>span]:ring-text-muted"
            aria-labelledby={autoUpdateTitleId}
            aria-describedby={autoUpdateHintId}
            checked={status?.auto_update ?? false}
            disabled={busy || controls.autoDisabled}
            onCheckedChange={change}
          />
        </div>

        {/* Row 3: Manual Upgrade */}
        <div className="flex flex-col gap-3 p-4 sm:flex-row sm:items-center sm:justify-between sm:gap-4 sm:px-5">
          <div className="min-w-0 flex-1 space-y-0.5">
            <div className="text-(length:--text-sm) font-medium text-foreground">手动升级</div>
            <p
              id={manualHintId}
              className="wrap-anywhere text-(length:--text-xs) text-text-secondary"
            >
              {controls.manualHint}
            </p>
          </div>
          {status?.active_task ? (
            <Link
              to={`/operations/tasks?task=${encodeURIComponent(status.active_task)}`}
              className="inline-flex items-center justify-center gap-1.5 rounded-(--radius-control) border-[1px] border-text-muted bg-surface-raised px-3 py-1.5 text-(length:--text-xs) font-medium text-foreground hover:bg-surface-muted"
            >
              <span>查看更新任务</span>
              <ArrowUpRight size={14} aria-hidden="true" />
            </Link>
          ) : (
            admin && (
              <Dialog
                open={!!confirmed}
                onOpenChange={(open) => {
                  if (!busy) setConfirmed(open ? status?.target : undefined);
                }}
              >
                <DialogTrigger asChild>
                  <Button
                    type="button"
                    variant="secondary"
                    size="sm"
                    className="enabled:border-text-muted!"
                    aria-describedby={manualHintId}
                    disabled={busy || controls.manualDisabled}
                  >
                    <Download size={14} aria-hidden="true" />
                    {status?.available && status.target?.version
                      ? `立即更新至 ${formatSoftwareVersion(status.target.version)}`
                      : '立即更新'}
                  </Button>
                </DialogTrigger>
                <DialogContent
                  title="更新 Agent"
                  className="wrap-anywhere"
                  description={`将 ${name} 的 Agent 从 ${formatSoftwareVersion(status?.current_version) || '当前版本'} 更新至 ${formatSoftwareVersion(confirmed?.version)}。更新期间管理连接会短暂中断。`}
                  footer={
                    <>
                      <DialogClose asChild>
                        <Button
                          variant="secondary"
                          className="enabled:border-text-muted!"
                          disabled={busy}
                        >
                          取消
                        </Button>
                      </DialogClose>
                      <Button
                        disabled={controls.manualDisabled}
                        loading={busy}
                        onClick={() => void submit()}
                      >
                        确认更新
                      </Button>
                    </>
                  }
                />
              </Dialog>
            )
          )}
        </div>
      </div>
    </section>
  );
}
