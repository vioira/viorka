import { Terminal } from 'lucide-react';
import { type ReactElement, useEffect, useRef, useState } from 'react';
import { useOutletContext } from 'react-router';
import type { Session } from '@/api/auth';
import type { NodeRecord } from '@/api/nodes';
import { type Enrollment, renewEnrollment } from '@/api/registration-tokens';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogClose, DialogContent, DialogTrigger } from '@/components/arc/dialog/dialog';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import { InstallInstructions } from './InstallInstructions';

export function NodeInstallDialog({ node, trigger }: { node: NodeRecord; trigger?: ReactElement }) {
  const session = useOutletContext<Session>();
  const [open, setOpen] = useState(false);
  const [result, setResult] = useState<Enrollment | null>(null);
  const [expired, setExpired] = useState(false);
  const [pending, setPending] = useState(false);
  const busy = useRef(false);
  const [, setError] = useToastFeedback('error');
  const [, setNotice] = useToastFeedback('success');
  useEffect(() => {
    if (!result) return;
    const timer = window.setTimeout(
      () => {
        setResult(null);
        setExpired(true);
      },
      Math.max(0, Date.parse(result.expires_at) - Date.now()),
    );
    return () => window.clearTimeout(timer);
  }, [result]);
  // Discard registration tokens when the node leaves the pending state.
  useEffect(() => {
    if (node.state !== 'pending') {
      setResult(null);
    }
    if (node.state === 'online') setOpen(false);
  }, [node.state]);
  async function generate() {
    if (busy.current || !['pending', 'offline', 'disabled'].includes(node.state)) return;
    busy.current = true;
    setPending(true);
    try {
      setResult(await renewEnrollment(session, node.id, node.state !== 'pending'));
      setExpired(false);
      setNotice('注册令牌已生成，请执行新安装命令完成注册。');
    } catch (cause) {
      setError(
        `${cause instanceof Error ? cause.message : '无法生成安装命令。'} 请刷新节点状态后重试；若请求中断，原 Agent 凭证或旧令牌可能已失效。`,
      );
    } finally {
      busy.current = false;
      setPending(false);
    }
  }
  if (session.user.role !== 'admin' || node.state === 'online') return null;
  const confirmReset = !result && node.state !== 'pending';
  return (
    <Dialog
      open={open}
      onOpenChange={(value) => {
        if (busy.current) return;
        setOpen(value);
        if (!value) setResult(null);
        else {
          setExpired(false);
          if (node.state === 'pending') void generate();
        }
      }}
    >
      <DialogTrigger asChild>
        {trigger ?? (
          <Button variant="secondary" aria-label={`安装 Agent：${node.name || node.id}`}>
            <Terminal size={16} aria-hidden="true" />
            安装 Agent
          </Button>
        )}
      </DialogTrigger>
      <DialogContent
        title={confirmReset ? '确认重新注册' : '安装 Agent'}
        description={
          confirmReset
            ? `重新注册 ${node.name || node.id}。`
            : `在 ${node.name || node.id} 上安装 Agent。`
        }
        className="[--dialog-width:720px]"
        footer={
          <>
            <DialogClose asChild>
              <Button variant="secondary" disabled={pending}>
                关闭弹框
              </Button>
            </DialogClose>
            {!result && (
              <Button
                variant={confirmReset ? 'danger' : 'primary'}
                loading={pending}
                disabled={pending || !['pending', 'offline', 'disabled'].includes(node.state)}
                onClick={generate}
              >
                <Terminal size={16} aria-hidden="true" />
                {confirmReset ? '确认重新注册' : '生成安装命令'}
              </Button>
            )}
          </>
        }
      >
        {result ? (
          <InstallInstructions enrollment={result} reenrollNode={node.id} />
        ) : confirmReset ? (
          <p className="text-text-secondary">
            确认重新注册后，原 Agent 凭证立即失效，节点转为待注册。节点
            ID、历史记录和服务草稿均保留。请在目标节点执行新命令。已有托管引擎需由支持引擎管理的
            Agent 上线核对，核对完成前暂停配置下发和相关服务的订阅导出。
          </p>
        ) : (
          <p role="status" className="text-text-secondary">
            {pending
              ? '正在生成注册令牌和安装命令…'
              : expired
                ? '令牌已过期，明文已清除，请重新生成安装命令。'
                : '重新生成后，旧令牌和安装命令立即失效。新令牌有效期为 15 分钟。'}
          </p>
        )}
      </DialogContent>
    </Dialog>
  );
}
