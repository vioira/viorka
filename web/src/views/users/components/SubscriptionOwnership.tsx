import { useEffect, useState } from 'react';
import type { Session } from '@/api/auth';
import { activeTeamAccounts, transferSubscriptionOwnership } from '@/api/engine-access';
import type { Account } from '@/api/users';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogClose, DialogContent } from '@/components/arc/dialog/dialog';
import { Select } from '@/components/arc/select/select';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';

export default function SubscriptionOwnership({
  session,
  account,
}: {
  session: Session;
  account: Account;
}) {
  const { toast } = useToastStack();
  const [admins, setAdmins] = useState<Account[]>([]);
  const [recipient, setRecipient] = useState('');
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (!open) return;
    const ctrl = new AbortController();
    activeTeamAccounts(ctrl.signal)
      .then((items) => {
        if (!ctrl.signal.aborted)
          setAdmins(items.filter((a) => a.role === 'admin' && a.id !== account.id));
      })
      .catch((e) => {
        if (!ctrl.signal.aborted)
          toast({
            id: `transfer-read-${account.id}`,
            type: 'error',
            title: '读取管理员失败',
            description: e instanceof Error ? e.message : '请重新打开移交窗口。',
          });
      });
    return () => ctrl.abort();
  }, [open, account.id, toast]);
  async function transfer() {
    if (!recipient || busy) return;
    setBusy(true);
    try {
      const out = await transferSubscriptionOwnership(session, account.id, recipient);
      setOpen(false);
      toast({
        id: `transfer-${account.id}`,
        type: 'success',
        title: `已移交 ${out.transferred_count} 个订阅`,
      });
    } catch (e) {
      toast({
        id: `transfer-${account.id}`,
        type: 'error',
        title: '订阅移交失败',
        description: e instanceof Error ? e.message : '请刷新后重试。',
      });
    } finally {
      setBusy(false);
    }
  }
  return (
    <section className="space-y-3 border-t border-border pt-5">
      <h3 className="font-medium">订阅归属</h3>
      <Button
        variant="secondary"
        onClick={() => {
          setRecipient('');
          setAdmins([]);
          setOpen(true);
        }}
      >
        移交订阅
      </Button>
      <Dialog
        open={open}
        onOpenChange={(v) => {
          if (!busy) setOpen(v);
        }}
      >
        <DialogContent
          title="移交订阅归属"
          description={`将 ${account.username} 名下的全部订阅移交给所选管理员，已有订阅链接继续有效。`}
          footer={
            <>
              <DialogClose asChild>
                <Button variant="secondary" disabled={busy}>
                  返回
                </Button>
              </DialogClose>
              <Button variant="danger" disabled={!recipient} loading={busy} onClick={transfer}>
                确认移交
              </Button>
            </>
          }
        >
          <Select
            label="接收管理员"
            value={recipient}
            onValueChange={setRecipient}
            options={admins.map((a) => ({ value: a.id, label: a.username }))}
            placeholder="选择管理员"
            disabled={busy || admins.length === 0}
          />
        </DialogContent>
      </Dialog>
    </section>
  );
}
