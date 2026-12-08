import { ChevronRight, RefreshCw } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import type { Session } from '@/api/auth';
import { recheckSingboxMetering } from '@/api/nodes';
import { Button } from '@/components/arc/button/button';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';

export const singboxMeteringUnavailable = '当前节点未检测到共享开户能力。';

export const singboxMeteringCheck = '依赖内核 nftables、conntrack 与 SO_MARK 权限。';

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
        description: capable ? undefined : '请核对环境要求后重试。',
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
    <div className="space-y-2.5 rounded-(--radius-control) border border-border-subtle bg-surface-muted p-3 text-(length:--text-xs) text-text-secondary">
      <p>
        在节点安装 <code className="font-mono text-foreground">nftables</code>（如{' '}
        <code className="font-mono text-foreground">sudo apt install nftables</code>
        ）后重新检测。
      </p>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <Button
          type="button"
          size="sm"
          variant="secondary"
          loading={checking}
          disabled={disabled}
          onClick={() => void recheck()}
        >
          <RefreshCw size={14} strokeWidth={1.75} aria-hidden="true" />
          重新检测环境
        </Button>
        <span>检测会短暂重连 Agent，不影响代理服务</span>
      </div>
      <details className="group border-t border-border-subtle pt-2">
        <summary className="inline-flex cursor-pointer list-none items-center gap-1 rounded-(--radius-control) text-text-secondary transition-colors duration-(--duration-fast) hover:text-foreground [&::-webkit-details-marker]:hidden">
          <ChevronRight
            size={14}
            strokeWidth={1.75}
            aria-hidden="true"
            className="shrink-0 transition-transform duration-(--duration-fast) group-open:rotate-90 motion-reduce:transition-none"
          />
          <span>查看完整环境要求</span>
        </summary>
        <ul className="mt-2 list-disc space-y-1 pl-4">
          <li>Linux（amd64/arm64）、systemd 或 OpenRC，Agent 以 root 运行</li>
          <li>内核支持 nftables、conntrack 与 SO_MARK</li>
          <li>
            自定义配置需启用 <code className="font-mono text-foreground">telemetry_v3</code> 且允许{' '}
            <code className="font-mono text-foreground">sing-box</code>
          </li>
        </ul>
      </details>
    </div>
  );
}
