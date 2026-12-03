import { useEffect, useState } from 'react';
import type { Session } from '@/api/auth';
import {
  getSubscriptionRecovery,
  type RecoveryOrphanUser,
  type RecoveryStatus,
  revokeRecoveryOrphan,
} from '@/api/subscriptions';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { useDialogFocus } from './useDialogFocus';

export default function RecoveryOrphans({
  engine,
  session,
  onRefresh,
}: {
  engine: RecoveryStatus;
  session: Session;
  onRefresh: () => Promise<void>;
}) {
  const { toast } = useToastStack();
  const focus = useDialogFocus();
  const [rows, setRows] = useState<RecoveryOrphanUser[] | null>(null);
  const [verified, setVerified] = useState(false);
  const [selected, setSelected] = useState<RecoveryOrphanUser | null>(null);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    const controller = new AbortController();
    setVerified(false);
    if (engine.orphan_scan_state === 'ready') {
      void getSubscriptionRecovery(engine.engine_id, controller.signal)
        .then((detail) => {
          if (controller.signal.aborted || detail.orphan_scan_state !== 'ready') return;
          setRows(detail.orphan_users ?? []);
          setVerified(true);
        })
        .catch((error: unknown) => {
          if (!controller.signal.aborted)
            toast({
              id: 'orphan-grants-read',
              type: 'error',
              title: '未能读取节点授权',
              description: error instanceof Error ? error.message : '请刷新后重试。',
            });
        });
    }
    return () => controller.abort();
  }, [engine, toast]);

  async function revoke() {
    if (!selected || !verified || saving) return;
    setSaving(true);
    try {
      await revokeRecoveryOrphan(engine.engine_id, selected, session);
      setSelected(null);
      setVerified(false);
      await onRefresh();
      toast({ id: 'orphan-grant-revoke', type: 'info', title: '已提交该身份的撤销任务' });
    } catch (error) {
      toast({
        id: 'orphan-grant-revoke',
        type: 'error',
        title: '未能撤销该身份',
        description: error instanceof Error ? error.message : '请刷新后重试。',
      });
    } finally {
      setSaving(false);
    }
  }

  return (
    <section className="space-y-3 border-t border-border-subtle pt-5" aria-label="节点独有的授权">
      <div className="flex items-center justify-between gap-2">
        <h3 className="text-(length:--text-sm) font-medium">节点独有的授权</h3>
        <Button
          size="sm"
          variant="ghost"
          disabled={saving || engine.orphan_scan_state !== 'ready'}
          onClick={() => void onRefresh()}
        >
          刷新授权
        </Button>
      </div>
      {engine.orphan_scan_state === 'scanning' ? (
        <p>正在核对节点身份。</p>
      ) : rows === null ? (
        <p>尚未读取核对结果。</p>
      ) : rows.length === 0 ? (
        <p>节点与面板的授权记录已核对。</p>
      ) : (
        <ul className="divide-y divide-border-subtle">
          {rows.map((row) => (
            <li
              key={row.grant_id}
              className="flex flex-wrap items-center justify-between gap-2 py-2"
            >
              <div className="min-w-0 space-y-1">
                <p className="wrap-anywhere">
                  {engine.services.find((s) => s.id === row.service_id)?.name ?? row.service_id}
                </p>
                <p className="font-mono text-(length:--text-xs) wrap-anywhere text-text-secondary">
                  {row.grant_id}
                </p>
              </div>
              <Button
                size="sm"
                variant="secondary"
                disabled={!verified || row.revoking || saving}
                onClick={() => setSelected(row)}
              >
                {row.revoking ? '等待撤销确认' : '撤销身份'}
              </Button>
            </li>
          ))}
        </ul>
      )}
      <Dialog
        open={!!selected}
        onOpenChange={(open) => {
          if (!open && !saving) setSelected(null);
        }}
      >
        <DialogContent
          {...focus}
          title="撤销节点上的这个身份？"
          description={`备份中没有身份 ${selected?.grant_id ?? ''} 的归属记录。节点确认后，此身份新建的连接将被拒绝，已有会话可以继续传输。`}
          footer={
            <>
              <Button variant="secondary" disabled={saving} onClick={() => setSelected(null)}>
                取消
              </Button>
              <Button
                variant="danger"
                disabled={!verified}
                loading={saving}
                onClick={() => void revoke()}
              >
                确认撤销身份
              </Button>
            </>
          }
        />
      </Dialog>
    </section>
  );
}
