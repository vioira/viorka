import { RefreshCw } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import type { Session } from '@/api/auth';
import { recheckSingboxMetering } from '@/api/nodes';
import { Button } from '@/components/arc/button/button';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';

export const singboxMeteringUnavailable = 'Panel 尚未收到 Agent 的 sing-box 共享开户能力。';

export const singboxMeteringCheck =
  '启用时会检查内核的 nftables、连接跟踪（conntrack）和套接字打标（SO_MARK）权限。';

export function useSingboxMeteringRecheck(
  nodeId: string,
  session: Session,
  refresh: () => Promise<void>,
) {
  const [checking, setChecking] = useState(false);
  const pending = useRef<AbortController | null>(null);
  const { toast } = useToastStack();
  useEffect(
    () => () => {
      pending.current?.abort();
      pending.current = null;
    },
    [],
  );

  async function recheck() {
    if (pending.current) return;
    const controller = new AbortController();
    pending.current = controller;
    setChecking(true);
    const id = `singbox-metering-check-${nodeId}`;
    try {
      const capable = await recheckSingboxMetering(nodeId, session, controller.signal);
      if (controller.signal.aborted) return;
      await refresh();
      if (controller.signal.aborted) return;
      toast({
        id,
        type: capable ? 'success' : 'warning',
        title: capable ? '节点支持共享开户与按用户计量' : '节点尚未满足共享开户条件',
        description: capable ? undefined : '请核对检测区域列出的环境要求后重试。',
      });
    } catch (error) {
      if (!controller.signal.aborted)
        toast({
          id,
          type: 'error',
          title: '环境检测未完成',
          description: error instanceof Error ? error.message : '请稍后重新检测。',
        });
    } finally {
      if (pending.current === controller) {
        pending.current = null;
        setChecking(false);
      }
    }
  }

  return { checking, recheck };
}

export default function SingboxMeteringHelp({
  checking,
  disabled,
  recheck,
}: {
  checking: boolean;
  disabled: boolean;
  recheck: () => Promise<void>;
}) {
  return (
    <div className="space-y-2 text-(length:--text-xs) text-text-secondary">
      <ol className="list-decimal space-y-1 pl-4">
        <li>
          在节点运行 <code>nft --version</code>。若找不到命令，请安装发行版的 <code>nftables</code>{' '}
          软件包。Debian 或 Ubuntu 可用 <code>sudo apt install nftables</code>。
        </li>
        <li>安装后点击「重新检测环境」。Agent 的默认配置已满足要求。</li>
      </ol>
      <Button
        type="button"
        size="sm"
        variant="secondary"
        loading={checking}
        disabled={disabled}
        onClick={() => void recheck()}
      >
        <RefreshCw size={14} aria-hidden="true" />
        重新检测环境
      </Button>
      <p>检测期间 Agent 会短暂重连管理连接，代理服务继续运行。</p>
      <p>
        若检测后仍无法勾选，请确认节点使用 Linux（amd64 或 arm64）和 systemd 或 OpenRC，并以 root
        运行支持共享开户的 Agent。如果自定义过 <code>telemetry_v3</code> 或 <code>engine</code>，
        请确认 Telemetry v3 已启用，且引擎配置允许 sing-box。
      </p>
      <p>{singboxMeteringCheck}</p>
    </div>
  );
}
