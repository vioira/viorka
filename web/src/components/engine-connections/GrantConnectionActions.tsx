import { Copy, QrCode } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { Button, type ButtonVariant } from '@/components/arc/button/button';
import { CopyButton } from '@/components/arc/copy-button/copy-button';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { Input } from '@/components/arc/input/input';
import { useCopyFeedback } from '@/components/arc/lib/use-copy-feedback';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import QRCode from '@/components/lazy-qr-code';

export interface GrantConnectionActionsProps {
  name: string;
  disabled?: boolean;
  loadLink: (signal: AbortSignal) => Promise<{ url: string }>;
  copyLabel?: string;
  qrLabel?: string;
  qrVariant?: ButtonVariant;
  buttonClassName?: string;
}

export default function GrantConnectionActions({
  name,
  disabled,
  loadLink,
  copyLabel = '复制连接链接',
  qrLabel = '查看二维码',
  qrVariant = 'ghost',
  buttonClassName,
}: GrantConnectionActionsProps) {
  const { copy } = useCopyFeedback();
  const { toast } = useToastStack();
  const [url, setUrl] = useState('');
  const [pending, setPending] = useState<'copy' | 'qr' | null>(null);
  const active = useRef<AbortController | null>(null);
  const trigger = useRef<HTMLButtonElement | null>(null);
  useEffect(() => () => active.current?.abort(), []);

  async function reveal(action: 'copy' | 'qr', button: HTMLButtonElement) {
    if (active.current) return;
    const controller = new AbortController();
    active.current = controller;
    trigger.current = button;
    setPending(action);
    try {
      const link = await loadLink(controller.signal);
      if (controller.signal.aborted) return;
      if (action === 'qr') {
        setUrl(link.url);
      } else {
        const copied = await copy(link.url);
        if (controller.signal.aborted) return;
        toast({
          id: 'grant-link-copy',
          type: copied ? 'success' : 'error',
          title: copied ? '已复制连接链接' : '复制失败，请手动复制连接链接',
        });
        if (!copied) setUrl(link.url);
      }
    } catch (error) {
      if (!controller.signal.aborted) {
        toast({
          id: 'grant-link-read',
          type: 'error',
          title: '未能读取连接链接',
          description: error instanceof Error ? error.message : '请刷新服务状态后重试。',
        });
      }
    } finally {
      if (!controller.signal.aborted) {
        active.current = null;
        setPending(null);
      }
    }
  }

  return (
    <>
      <Button
        type="button"
        variant="secondary"
        size="sm"
        className={buttonClassName}
        disabled={disabled || !!pending}
        loading={pending === 'copy'}
        aria-label={`复制 ${name} 的连接链接`}
        onClick={(event) => void reveal('copy', event.currentTarget)}
      >
        <Copy size={14} strokeWidth={1.75} aria-hidden="true" />
        {copyLabel}
      </Button>
      <Button
        type="button"
        variant={qrVariant}
        size="sm"
        className={buttonClassName}
        disabled={disabled || !!pending}
        loading={pending === 'qr'}
        aria-haspopup="dialog"
        aria-label={`查看 ${name} 的连接二维码`}
        onClick={(event) => void reveal('qr', event.currentTarget)}
      >
        <QrCode size={14} strokeWidth={1.75} aria-hidden="true" />
        {qrLabel}
      </Button>
      <Dialog
        open={!!url}
        onOpenChange={(open) => {
          if (!open) setUrl('');
        }}
      >
        <DialogContent
          title={name}
          description="使用代理客户端扫码导入。链接和二维码均含连接凭据。"
          onCloseAutoFocus={(event) => {
            event.preventDefault();
            trigger.current?.focus();
          }}
        >
          {url && (
            <div className="grid min-w-0 gap-4">
              <div className="mx-auto w-56 max-w-full rounded-(--radius-control) bg-white p-4">
                <QRCode
                  value={url}
                  size={192}
                  className="block h-auto w-full"
                  role="img"
                  aria-label={`${name} 的连接二维码`}
                />
              </div>
              <div className="flex min-w-0 flex-col gap-2 sm:flex-row sm:items-end">
                <div className="min-w-0 flex-1">
                  <Input
                    label="连接链接"
                    value={url}
                    readOnly
                    spellCheck={false}
                    onFocus={(event) => event.currentTarget.select()}
                  />
                </div>
                <CopyButton value={url} label="复制链接" className="w-full sm:w-auto" />
              </div>
            </div>
          )}
        </DialogContent>
      </Dialog>
    </>
  );
}
