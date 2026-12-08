import { Copy } from 'lucide-react';
import { useState } from 'react';
import QRCode from 'react-qr-code';
import type { MemberSubscriptionLink } from '@/api/members';
import { type SubscriptionFormat, subscriptionFormats } from '@/api/subscriptions';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { Input } from '@/components/arc/input/input';
import { useCopyFeedback } from '@/components/arc/lib/use-copy-feedback';
import { Select } from '@/components/arc/select/select';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { useDialogFocus } from './useDialogFocus';

const importHelp: Record<'auto' | SubscriptionFormat, string> = {
  auto: '在浏览器打开链接可查看订阅与额度。导入客户端时可选择对应格式。',
  mihomo: '在 Mihomo / Clash 客户端新建远程配置，粘贴此链接并更新配置。',
  'sing-box':
    '新建 sing-box 远程配置并粘贴链接。订阅优先读取 User-Agent 中的内核版本，客户端未上报时可在此链接末尾追加 &client_version=实际内核版本。',
  loon: '在 Loon 中添加远程配置，将此链接填入配置 URL。',
  shadowrocket: '在 Shadowrocket 中添加订阅，粘贴此链接并更新节点。',
  'quantumult-x': '在 Quantumult X 中添加服务器资源（server_remote），粘贴此链接。',
  surge: '在 Surge 策略组中选择外部代理列表，将此链接填入列表 URL。',
  stash: '在 Stash 中从 URL 下载配置，粘贴此链接。',
  generic: '在支持 Base64 节点列表的客户端中添加订阅，粘贴此链接。',
};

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
              <p className="text-(length:--text-sm)">{importHelp[link.value]}</p>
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
