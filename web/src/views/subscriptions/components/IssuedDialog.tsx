import { Copy } from 'lucide-react';
import { useState } from 'react';
import type { MemberSubscriptionLink } from '@/api/members';
import { subscriptionFormats } from '@/api/subscriptions';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { Input } from '@/components/arc/input/input';
import { useCopyFeedback } from '@/components/arc/lib/use-copy-feedback';
import { Select } from '@/components/arc/select/select';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import QRCode from '@/components/lazy-qr-code';
import SubscriptionImportButton from '@/components/subscription-import-button';
import { clientFormatMeta } from '@/utils/subscription-import';
import { useDialogFocus } from './useDialogFocus';

export default function IssuedDialog({
  issued,
  onClose,
  returnFocus,
}: {
  issued: MemberSubscriptionLink;
  onClose: () => void;
  returnFocus: () => HTMLElement | null;
}) {
  const { toast } = useToastStack();
  const { copy } = useCopyFeedback();
  const dialogFocus = useDialogFocus(returnFocus);
  const [format, setFormat] = useState('auto');

  async function copyLink(value: string) {
    if (await copy(value)) {
      toast({ type: 'success', title: '订阅链接已复制' });
    } else {
      toast({
        id: 'subscription-copy',
        type: 'error',
        title: '未能复制订阅链接',
        description: '请选择链接并手动复制。',
      });
    }
  }

  const links = [
    { value: 'auto' as const, label: '自动识别', url: issued.url },
    ...subscriptionFormats.flatMap((option) => {
      const url = issued.format_urls[option.value];
      return url ? [{ ...option, url }] : [];
    }),
  ];
  const link = links.find((entry) => entry.value === format) ?? links[0];

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent
        {...dialogFocus}
        data-subscription-management
        title={`“${issued.name}”的订阅链接`}
        className="[--dialog-width:680px]"
        footer={
          <>
            <Button variant="secondary" onClick={onClose}>
              完成
            </Button>
            <Button onClick={() => void copyLink(link.url)}>
              <Copy size={16} strokeWidth={1.75} aria-hidden="true" />
              复制链接
            </Button>
          </>
        }
      >
        <div className="space-y-5">
          <Select label="导入格式" value={link.value} onValueChange={setFormat} options={links} />

          <div className="flex flex-col items-start gap-5 sm:flex-row">
            <div className="min-w-0 flex-1 space-y-3 w-full">
              <Input
                label="订阅链接"
                value={link.url}
                readOnly
                className="font-mono text-(length:--text-xs)"
                onFocus={(event) => event.currentTarget.select()}
              />
              <p className="text-(length:--text-sm)">{clientFormatMeta[link.value].hint}</p>
              <SubscriptionImportButton format={link.value} url={link.url} name={issued.name} />
              <p className="text-(length:--text-xs) text-text-secondary">
                链接包含访问凭证。轮换或吊销后，旧链接立即失效，已下载的节点配置仍可能使用。
              </p>
            </div>
            <div className="flex shrink-0 flex-col items-center gap-2 self-center sm:self-start">
              <div className="rounded-(--radius-control) border-[1px] border-border bg-white p-3">
                <QRCode
                  value={link.url}
                  size={148}
                  className="block h-auto w-full"
                  role="img"
                  aria-label="当前订阅链接二维码"
                />
              </div>
            </div>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
