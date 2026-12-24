import { useEffect, useRef, useState } from 'react';
import { getMemberSubscriptionLink } from '@/api/members';
import { Button } from '@/components/arc/button/button';
import { CopyButton } from '@/components/arc/copy-button/copy-button';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { Input } from '@/components/arc/input/input';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import InitialSkeleton from '@/components/initial-skeleton';
import QRCode from '@/components/lazy-qr-code';
import { useDialogFocus } from './useDialogFocus';

interface Props {
  member: { id: string; username: string } | null;
  onClose: () => void;
}

export default function MemberQuickQrDialog({ member, onClose }: Props) {
  const { toast } = useToastStack();
  const dialogFocus = useDialogFocus();
  const [url, setUrl] = useState('');
  const [loading, setLoading] = useState(false);
  const abortRef = useRef<AbortController | null>(null);

  useEffect(() => {
    abortRef.current?.abort();
    setUrl('');
    if (!member) return;
    const controller = new AbortController();
    abortRef.current = controller;
    setLoading(true);
    getMemberSubscriptionLink(member.id, controller.signal)
      .then((res) => {
        if (!controller.signal.aborted) setUrl(res.url ?? '');
      })
      .catch((error: unknown) => {
        if (!controller.signal.aborted) {
          toast({
            id: `member-quick-qr-${member.id}`,
            type: 'error',
            title: '未能读取订阅链接',
            description: error instanceof Error ? error.message : '请刷新或前往配置页查看。',
          });
        }
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [member, toast]);

  return (
    <Dialog open={member !== null} onOpenChange={(next) => !next && onClose()}>
      {member && (
        <DialogContent
          {...dialogFocus}
          title={`${member.username} 个人订阅链接`}
          description="客户端扫码导入或复制自动识别链接，浏览器打开可查看额度门户。"
          footer={
            <Button type="button" variant="secondary" onClick={onClose}>
              关闭
            </Button>
          }
        >
          {loading ? (
            <InitialSkeleton label="正在读取订阅链接" lines={3} />
          ) : !url ? (
            <p className="py-6 text-center text-(length:--text-sm) text-text-secondary">
              暂未获取到有效订阅链接。
            </p>
          ) : (
            <div className="flex flex-col items-center gap-4 py-1">
              <div className="rounded-(--radius-control) border-[1px] border-border bg-white p-3">
                <QRCode value={url} size={160} />
              </div>
              <div className="flex w-full items-center gap-2">
                <div className="min-w-0 flex-1">
                  <Input
                    label="个人订阅链接"
                    hideLabel
                    readOnly
                    value={url}
                    onFocus={(event) => event.currentTarget.select()}
                  />
                </div>
                <CopyButton value={url} label="复制链接" />
              </div>
            </div>
          )}
        </DialogContent>
      )}
    </Dialog>
  );
}
