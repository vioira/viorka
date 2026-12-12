import { RefreshCw } from 'lucide-react';
import { useEffect, useId, useState } from 'react';
import { getSettings } from '@/api/settings';
import { Button } from '@/components/arc/button/button';
import { CopyButton } from '@/components/arc/copy-button/copy-button';
import { Select } from '@/components/arc/select/select';
import { Switch } from '@/components/arc/switch/switch';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import { GitHubProxyFields } from './GitHubProxyFields';
import { buildInstallScript, installPlatforms, normalizeGitHubProxy } from './install-script';

export function InstallInstructions({
  token,
  reenrollNode,
  registration = false,
  os,
}: {
  token?: string;
  reenrollNode?: string;
  registration?: boolean;
  os?: string;
}) {
  const [origin, setOrigin] = useState('');
  const [platform, setPlatform] = useState(
    installPlatforms.find((item) => item.value === os)?.value ?? 'linux',
  );
  const [probeOnly, setProbeOnly] = useState(false);
  const probeDescription = useId();
  const [proxyChoice, setProxyChoice] = useState('direct');
  const [customProxy, setCustomProxy] = useState('');
  const [loading, setLoading] = useState(true);
  const [attempt, setAttempt] = useState(0);
  const [, setError] = useToastFeedback('error');
  // biome-ignore lint/correctness/useExhaustiveDependencies: attempt explicitly retries a failed settings request.
  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    getSettings(controller.signal)
      .then(({ active_origin }) => {
        if (controller.signal.aborted) return;
        buildInstallScript(active_origin, token, reenrollNode, registration);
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
  }, [token, reenrollNode, registration, attempt, setError]);

  const githubProxy =
    proxyChoice === 'custom' ? normalizeGitHubProxy(customProxy.trim()) : proxyChoice;
  const script =
    origin && githubProxy
      ? buildInstallScript(
          origin,
          token,
          reenrollNode,
          registration,
          githubProxy === 'direct' ? undefined : githubProxy,
          probeOnly,
          platform,
        )
      : '';
  let unavailableReason = '安装命令不可用，请检查面板当前公开地址是否为 HTTPS。';
  if (loading) unavailableReason = '正在读取面板地址…';
  else if (origin && !githubProxy) unavailableReason = '请输入有效的 HTTPS 代理地址。';

  return (
    <section aria-label="安装并注册节点" className="min-w-0 space-y-3" aria-busy={loading}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="font-medium">安装并注册节点</h3>
        <CopyButton
          className="overflow-clip"
          disabled={!script || loading}
          value={script}
          label="复制安装命令"
        />
      </div>
      <p className="text-(length:--text-xs) text-text-secondary">
        {token
          ? `命令含${registration ? '批量' : '一次性'}注册令牌，可能保存在终端历史中，请勿分享。`
          : '请在目标节点的交互终端执行命令，按提示粘贴注册令牌。'}
      </p>
      <Select
        label="节点操作系统"
        options={installPlatforms}
        value={platform}
        onValueChange={setPlatform}
      />
      {platform === 'linux' ? (
        <div className="space-y-1">
          <Switch
            label="仅运行探针"
            checked={probeOnly}
            onCheckedChange={setProbeOnly}
            aria-describedby={probeDescription}
          />
          <p id={probeDescription} className="text-(length:--text-xs) text-text-secondary">
            采集指标并探测网络，不管理代理引擎。ARM32、MIPS、群晖 DSM 和 procd 后台新装自动启用。
          </p>
        </div>
      ) : (
        <p className="text-(length:--text-xs) text-text-secondary">
          仅支持 amd64 和 arm64 纯探针。使用安装脚本升级，不支持引擎管理或远程更新。
        </p>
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
            请仅使用信任的代理，安装脚本和发布文件将通过该代理下载。
          </p>
        )}
      </div>
      <pre
        role="region"
        // biome-ignore lint/a11y/noNoninteractiveTabindex: Keyboard users must be able to scroll the script region.
        tabIndex={0}
        aria-label="安装注册命令"
        className="max-h-52 overflow-auto whitespace-pre-wrap break-all rounded-(--radius-control) bg-surface-muted p-4 text-(length:--text-xs)"
      >
        <code>{script || unavailableReason}</code>
      </pre>
      {!origin && (
        <Button
          variant="secondary"
          disabled={loading}
          onClick={() => setAttempt((value) => value + 1)}
        >
          <RefreshCw size={16} aria-hidden="true" />
          重新读取面板地址
        </Button>
      )}
      <p className="text-(length:--text-xs) text-text-secondary">
        {platform === 'windows'
          ? '在管理员 64 位 PowerShell 中执行，需要系统 curl.exe。安装后检查 ViorkaAgent 服务和应用程序事件日志。'
          : platform === 'darwin'
            ? '在 root 终端执行，需要 curl、shasum 和 Perl。安装后通过 launchd 管理服务。'
            : platform === 'freebsd'
              ? '在 root 终端执行，需要 curl、sha256 和 timeout。安装后运行 service viorka_agent status 检查服务。'
              : '在 root 终端执行，需要 curl 和 sha256sum。私有 CA 可通过 --ca-file=/绝对路径/ca.pem 指定。'}
      </p>
    </section>
  );
}
