import { ChevronDown, ChevronUp, Eye, EyeOff, RefreshCw } from 'lucide-react';
import { useEffect, useId, useState } from 'react';
import { getAgentHeaderSecret } from '@/api/agent-user-agent';
import { engineNames } from '@/api/engines';
import type { RegistrationSecret } from '@/api/registration';
import type { Enrollment } from '@/api/registration-tokens';
import { getSettings } from '@/api/settings';
import { Button } from '@/components/arc/button/button';
import { CopyButton } from '@/components/arc/copy-button/copy-button';
import { Select } from '@/components/arc/select/select';
import InitialSkeleton from '@/components/initial-skeleton';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import { GitHubProxyFields } from './GitHubProxyFields';
import { buildInstallScript, buildUninstallScript, normalizeGitHubProxy } from './install-script';
import { EnrollmentToken, RegistrationSummary } from './RegistrationToken';

type InstallProps =
  | { enrollment: Enrollment; reenrollNode?: string; registration?: false }
  | { enrollment: RegistrationSecret; reenrollNode?: never; registration: true };

export function InstallInstructions(props: InstallProps) {
  const { enrollment, reenrollNode, registration } = props;
  const [origin, setOrigin] = useState('');
  const [agentHeader, setAgentHeader] = useState<string>();
  const [loading, setLoading] = useState(true);
  const [attempt, setAttempt] = useState(0);
  const [, setError] = useToastFeedback('error');
  // biome-ignore lint/correctness/useExhaustiveDependencies: attempt explicitly retries a failed settings request.
  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setError('');
    setOrigin('');
    setAgentHeader(undefined);
    getSettings(controller.signal)
      .then(async ({ active_origin, agent_user_agent_required }) => {
        const header = agent_user_agent_required
          ? (await getAgentHeaderSecret(controller.signal)).current
          : undefined;
        if (controller.signal.aborted) return;
        if (agent_user_agent_required && !header)
          throw new Error('节点 User-Agent 不可用，请重新读取。');
        buildInstallScript(
          active_origin,
          enrollment.token,
          reenrollNode,
          registration,
          undefined,
          false,
          header,
        );
        setAgentHeader(header);
        setOrigin(active_origin);
      })
      .catch((cause) => {
        if (!controller.signal.aborted)
          setError(cause instanceof Error ? cause.message : '无法读取面板地址，请重试。');
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [enrollment.token, reenrollNode, registration, attempt, setError]);

  return (
    <section aria-label="安装并注册节点" className="min-w-0 space-y-4" aria-busy={loading}>
      <RegistrationSummary
        expiresAt={enrollment.expires_at}
        batch={props.registration ? props.enrollment : undefined}
      />
      <CommandControls {...props} origin={origin} agentHeader={agentHeader} />
      {loading ? (
        <InitialSkeleton label="正在读取面板地址" lines={1} />
      ) : !origin ? (
        <Button variant="secondary" onClick={() => setAttempt((value) => value + 1)}>
          <RefreshCw size={16} aria-hidden="true" />
          重新读取面板地址
        </Button>
      ) : null}
    </section>
  );
}

export function UninstallInstructions() {
  return (
    <section aria-label="卸载 Agent" className="min-w-0 space-y-3">
      <h2 className="text-(length:--text-base) font-medium">卸载 Agent</h2>
      <div className="rounded-(--radius-surface) border-[1px] border-border bg-surface p-4 sm:px-5">
        <CommandControls uninstall />
      </div>
    </section>
  );
}

const installModes = [
  { value: 'auto', label: '自动适配（推荐）' },
  { value: 'probe', label: '仅运行探针' },
  ...engineNames.map((value) => ({ value, label: `单引擎（${value}）` })),
];

type CommandProps =
  | { uninstall: true }
  | (InstallProps & { uninstall?: false; origin: string; agentHeader?: string });

function CommandControls(props: CommandProps) {
  const [revealed, setRevealed] = useState(false);
  const [advanced, setAdvanced] = useState(false);
  const [mode, setMode] = useState('auto');
  const engine = engineNames.find((name) => name === mode);
  const [proxyChoice, setProxyChoice] = useState('direct');
  const [customProxy, setCustomProxy] = useState('');
  const VisibilityIcon = revealed ? EyeOff : Eye;
  const OptionsIcon = advanced ? ChevronUp : ChevronDown;
  const detailsId = useId();
  const optionsId = useId();
  const proxy =
    proxyChoice === 'direct'
      ? undefined
      : proxyChoice === 'custom'
        ? normalizeGitHubProxy(customProxy.trim())
        : proxyChoice;
  const script =
    proxy === ''
      ? ''
      : props.uninstall
        ? buildUninstallScript(proxy)
        : props.origin &&
          buildInstallScript(
            props.origin,
            props.enrollment.token,
            props.reenrollNode,
            props.registration,
            proxy,
            engine ?? mode === 'probe',
            props.agentHeader,
          );

  return (
    <div className="min-w-0 space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        {props.uninstall ? (
          <p>仅移除 Agent，保留本地配置、状态和代理服务。</p>
        ) : (
          <h3 className="font-medium">
            {props.registration ? '批量安装并注册' : '安装并注册节点'}
          </h3>
        )}
        <CopyButton
          className="overflow-clip"
          disabled={!script}
          value={script}
          label={props.uninstall ? '复制卸载命令' : '复制安装命令'}
        />
      </div>
      <div className="space-y-1 text-(length:--text-sm) text-text-secondary">
        {!props.uninstall && props.agentHeader && (
          <p>命令含注册令牌和节点 User-Agent，请使用支持自定义 UA 的新版安装器并妥善保管命令。</p>
        )}
        {engine ? (
          <p>
            仅限全新安装到支持托管引擎的 Linux amd64 或 arm64 节点。请以 root
            身份执行，已有配置需在节点上调整。
          </p>
        ) : (
          <p>
            {!props.uninstall &&
            props.registration &&
            props.enrollment.used_count < props.enrollment.max_uses
              ? '在每台节点执行同一条命令，自动识别系统和架构。'
              : '自动识别系统和架构。'}
            Linux、macOS 和 FreeBSD 以 root 身份在 sh、bash 或 zsh 中执行，Windows 使用管理员 64 位
            PowerShell。
          </p>
        )}
        {!props.uninstall && !props.reenrollNode && (mode === 'auto' || mode === 'realm') && (
          <p>在支持 Realm 的 Linux 宿主机上，新安装会尝试加载 nf_conntrack 并配置开机加载。</p>
        )}
        {!props.uninstall && (
          <p>
            命令含{props.registration ? '批量' : '一次性'}注册令牌，可能保存在终端历史中，请勿分享。
          </p>
        )}
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <Button
          variant="secondary"
          size="sm"
          aria-expanded={revealed}
          aria-controls={revealed ? detailsId : undefined}
          onClick={() => setRevealed(!revealed)}
        >
          <VisibilityIcon size={16} aria-hidden="true" />
          {revealed ? '收起' : '查看'}
          {props.uninstall ? '卸载命令' : '命令与令牌'}
        </Button>
        <Button
          variant="ghost"
          size="sm"
          aria-expanded={advanced}
          aria-controls={advanced ? optionsId : undefined}
          onClick={() => setAdvanced(!advanced)}
        >
          高级选项
          <OptionsIcon size={16} aria-hidden="true" />
        </Button>
        {!advanced && (mode !== 'auto' || proxy) && (
          <span className="wrap-anywhere text-(length:--text-xs) text-text-secondary">
            {[
              mode !== 'auto' && installModes.find((item) => item.value === mode)?.label,
              proxy && `下载代理 ${proxy}`,
            ]
              .filter(Boolean)
              .join(' / ')}
          </span>
        )}
      </div>
      {advanced && (
        <div id={optionsId} className="space-y-4">
          {!props.uninstall && (
            <div className="space-y-2">
              <Select
                label="运行模式"
                options={installModes}
                value={mode}
                onValueChange={setMode}
              />
              <p className="text-(length:--text-xs) text-text-secondary">
                {engine
                  ? `只管理 ${engine}，不会自动安装引擎。全局探测使用节点本地目标，可在注册后改用节点独立配置。`
                  : '新装时自动适配平台能力。仅运行探针时采集指标、探测网络，不管理代理引擎。'}
              </p>
            </div>
          )}
          <div className="space-y-2">
            <GitHubProxyFields
              choice={proxyChoice}
              custom={customProxy}
              onChoice={setProxyChoice}
              onCustom={setCustomProxy}
            />
            {proxyChoice !== 'direct' && (
              <p className="text-(length:--text-xs) text-text-secondary">
                请仅使用可信代理，脚本{props.uninstall ? '' : '和发布文件'}将通过该代理下载。
              </p>
            )}
          </div>
        </div>
      )}
      {proxy === '' && (
        <p className="text-(length:--text-xs) text-text-secondary">
          请在高级选项中输入有效的 HTTPS 代理地址。
        </p>
      )}
      {revealed && (
        <div id={detailsId} className="min-w-0 space-y-3">
          {script && (
            <pre
              role="region"
              // biome-ignore lint/a11y/noNoninteractiveTabindex: Keyboard users must be able to scroll the script region.
              tabIndex={0}
              aria-label={props.uninstall ? '卸载命令' : '安装注册命令'}
              className="max-h-52 overflow-auto whitespace-pre-wrap break-all rounded-(--radius-control) bg-surface-muted p-4 text-(length:--text-xs)"
            >
              <code>{script}</code>
            </pre>
          )}
          {!props.uninstall && <EnrollmentToken token={props.enrollment.token} />}
        </div>
      )}
    </div>
  );
}
