import { Copy, QrCode } from 'lucide-react';
import { useIsPresent } from 'motion/react';
import { type RefObject, useLayoutEffect, useRef, useState } from 'react';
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
  requestRef: RefObject<AbortController | null>;
  loadLink: (signal: AbortSignal) => Promise<{ url: string }>;
  qrLabel?: string;
  qrVariant?: ButtonVariant;
  buttonClassName?: string;
}

export default function GrantConnectionActions({
  name,
  disabled,
  requestRef,
  loadLink,
  qrLabel = '查看二维码',
  qrVariant = 'ghost',
  buttonClassName = '',
}: GrantConnectionActionsProps) {
  const { copy } = useCopyFeedback();
  const { toast, dismiss } = useToastStack();
  const present = useIsPresent();
  const [link, setLink] = useState<{ url: string; controller: AbortController } | null>(null);
  const [pending, setPending] = useState<'copy' | 'qr' | null>(null);
  const active = useRef<AbortController | null>(null);
  const trigger = useRef<HTMLButtonElement | null>(null);
  // A closing drawer stays mounted for its exit animation.
  useLayoutEffect(() => {
    if (!present || disabled) setLink(null);
    return () => active.current?.abort();
  }, [present, disabled]);
  useLayoutEffect(() => () => link?.controller.abort(), [link]);

  async function reveal(action: 'copy' | 'qr', button: HTMLButtonElement) {
    if (active.current || !present || disabled) return;
    // Only the latest row in this list may copy credentials or open a dialog.
    requestRef.current?.abort();
    const controller = new AbortController();
    requestRef.current = controller;
    active.current = controller;
    trigger.current = button;
    dismiss('grant-link-read');
    dismiss('grant-link-copy');
    setPending(action);
    // A clipboard permission prompt may still be pending when the user switches back.
    const release = () => {
      if (active.current !== controller) return;
      if (requestRef.current === controller) requestRef.current = null;
      active.current = null;
      setPending(null);
    };
    controller.signal.addEventListener('abort', release, { once: true });
    try {
      const { url } = await loadLink(controller.signal);
      if (controller.signal.aborted) return;
      if (action === 'qr') {
        setLink({ url, controller });
      } else {
        const copied = await copy(url, undefined, controller.signal);
        if (controller.signal.aborted) return;
        toast({
          id: 'grant-link-copy',
          type: copied ? 'success' : 'error',
          title: copied ? '已复制代理链接' : '复制失败，请手动复制代理链接',
        });
        if (!copied) setLink({ url, controller });
      }
    } catch (error) {
      if (!controller.signal.aborted) {
        toast({
          id: 'grant-link-read',
          type: 'error',
          title: '未能读取代理链接',
          description: error instanceof Error ? error.message : '请刷新服务状态后重试。',
        });
      }
    } finally {
      controller.signal.removeEventListener('abort', release);
      release();
    }
  }

  return (
    <>
      <Button
        type="button"
        variant="secondary"
        size="sm"
        className={`border-text-muted! ${buttonClassName}`}
        disabled={disabled || pending === 'qr'}
        loading={pending === 'copy'}
        aria-label={`复制 ${name} 的连接链接`}
        onClick={(event) => void reveal('copy', event.currentTarget)}
      >
        <Copy size={14} strokeWidth={1.75} aria-hidden="true" />
        复制链接
      </Button>
      <Button
        type="button"
        variant={qrVariant}
        size="sm"
        className={
          qrVariant === 'secondary' ? `border-text-muted! ${buttonClassName}` : buttonClassName
        }
        disabled={disabled || pending === 'copy'}
        loading={pending === 'qr'}
        aria-haspopup="dialog"
        aria-label={`查看 ${name} 的连接二维码`}
        onClick={(event) => void reveal('qr', event.currentTarget)}
      >
        <QrCode size={14} strokeWidth={1.75} aria-hidden="true" />
        {qrLabel}
      </Button>
      <Dialog
        open={!!link}
        onOpenChange={(open) => {
          if (!open) setLink(null);
        }}
      >
        <DialogContent
          title="连接二维码"
          description="请用代理客户端扫码。链接和二维码均含连接凭据。"
          footer={
            link && (
              <>
                <Button type="button" variant="ghost" size="sm" onClick={() => setLink(null)}>
                  关闭
                </Button>
                <CopyButton
                  value={link.url}
                  signal={link.controller.signal}
                  label="复制链接"
                  className="border-text-muted!"
                />
              </>
            )
          }
          onCloseAutoFocus={(event) => {
            event.preventDefault();
            trigger.current?.focus();
          }}
        >
          {link && (
            <div className="grid min-w-0 gap-4">
              <div className="mx-auto w-[clamp(8rem,100dvh-11.5rem,14rem)] max-w-full rounded-(--radius-control) bg-white p-4">
                <QRCode
                  value={link.url}
                  size={192}
                  className="block h-auto w-full"
                  role="img"
                  aria-label={`${name} 的连接二维码`}
                />
              </div>
              <p className="text-center font-medium wrap-anywhere">{name}</p>
              <Input
                label="代理链接"
                className="border-text-muted! focus:border-(--accent-strong)!"
                value={link.url}
                readOnly
                spellCheck={false}
                onFocus={(event) => event.currentTarget.select()}
              />
            </div>
          )}
        </DialogContent>
      </Dialog>
    </>
  );
}
