import { Check, Loader2, RefreshCw, ShieldAlert, UserX } from 'lucide-react';
import { useCallback, useEffect, useState } from 'react';
import type { Session } from '@/api/auth';
import {
  getSubscriptionRecovery,
  type RecoveryOrphanUser,
  type RecoveryStatus,
  revokeRecoveryOrphan,
} from '@/api/subscriptions';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { EndpointCopyButton } from '@/components/card-kit';
import InitialSkeleton from '@/components/initial-skeleton';
import { useDialogFocus } from './useDialogFocus';

export interface RecoveryOrphansProps {
  stepNumber: number;
  engine: RecoveryStatus;
  session: Session;
  onRefresh: () => Promise<void>;
}

export default function RecoveryOrphans({
  stepNumber,
  engine,
  session,
  onRefresh,
}: RecoveryOrphansProps) {
  const { toast } = useToastStack();
  const focus = useDialogFocus();
  const [rows, setRows] = useState<RecoveryOrphanUser[] | null>(null);
  const [verified, setVerified] = useState(false);
  const [loadingList, setLoadingList] = useState(false);
  const [readError, setReadError] = useState('');
  const [reloadTick, setReloadTick] = useState(0);
  const [selected, setSelected] = useState<RecoveryOrphanUser | null>(null);
  const [saving, setSaving] = useState(false);

  const scanState = engine.orphan_scan_state;

  useEffect(() => {
    void reloadTick;
    const controller = new AbortController();
    setVerified(false);
    setReadError('');
    if (engine.orphan_scan_state !== 'ready') {
      setLoadingList(false);
      return () => controller.abort();
    }
    setLoadingList(true);
    void getSubscriptionRecovery(engine.engine_id, controller.signal)
      .then((detail) => {
        if (controller.signal.aborted || detail.orphan_scan_state !== 'ready') return;
        setRows(detail.orphan_users ?? []);
        setVerified(true);
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted) return;
        const message = error instanceof Error ? error.message : '请刷新后重试。';
        setReadError(message);
        toast({
          id: 'orphan-grants-read',
          type: 'error',
          title: '未能读取节点授权清单',
          description: message,
        });
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoadingList(false);
      });
    return () => controller.abort();
  }, [engine, reloadTick, toast]);

  const handleRefresh = useCallback(async () => {
    await onRefresh();
    setReloadTick((value) => value + 1);
  }, [onRefresh]);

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

  const scanning = scanState === 'scanning';
  const orphanCount = rows?.length ?? engine.orphan_count ?? 0;
  const completed = engine.state === 'matched' && !scanning && verified && orphanCount === 0;
  const serviceNameById = (serviceId: string) =>
    engine.services.find((service) => service.id === serviceId)?.name ?? serviceId;

  return (
    <section
      aria-label={`步骤 ${stepNumber}：清理节点独有授权`}
      className="rounded-(--radius-control) border border-border bg-surface p-4 sm:p-5"
    >
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex min-w-0 items-start gap-3">
          <span
            aria-hidden="true"
            className={`mt-0.5 flex size-6 shrink-0 items-center justify-center rounded-full border text-(length:--text-xs) font-medium tabular-nums ${
              completed
                ? 'border-success/35 bg-(--success-muted) text-(--status-positive-text)'
                : scanning
                  ? 'border-(--info)/35 bg-(--info-muted) text-(--status-information-text)'
                  : orphanCount > 0
                    ? 'border-warning/35 bg-(--warning-muted) text-(--status-warning-text)'
                    : 'border-border bg-surface-muted text-text-secondary'
            }`}
          >
            {completed ? <Check size={13} strokeWidth={2} /> : stepNumber}
          </span>
          <div className="min-w-0 space-y-1">
            <div className="flex flex-wrap items-center gap-2">
              <h3 className="text-(length:--text-sm) font-medium text-foreground">
                清理节点独有授权
              </h3>
              <Badge
                tone={
                  scanning
                    ? 'info'
                    : completed
                      ? 'success'
                      : orphanCount > 0
                        ? 'warning'
                        : 'neutral'
                }
                size="sm"
                className="tabular-nums"
              >
                {scanning
                  ? '正在扫描'
                  : completed
                    ? '已核对一致'
                    : orphanCount > 0
                      ? `${orphanCount} 个待处理`
                      : '待读取'}
              </Badge>
            </div>
            <p className="text-(length:--text-xs) text-text-secondary">
              比对节点与备份的共享授权清单，仅撤销不在面板归属记录中的身份；节点凭据保持在本地。
            </p>
          </div>
        </div>

        <Button
          type="button"
          size="sm"
          variant="secondary"
          loading={loadingList}
          disabled={saving || scanning || loadingList}
          onClick={() => void handleRefresh()}
        >
          <RefreshCw size={14} strokeWidth={1.75} aria-hidden="true" />
          刷新授权
        </Button>
      </div>

      <div className="mt-4">
        {scanning ? (
          <div className="flex items-center gap-2.5 rounded-(--radius-control) border border-border-subtle bg-surface-muted/45 px-3.5 py-3 text-(length:--text-xs) text-text-secondary">
            <Loader2
              size={14}
              strokeWidth={1.75}
              className="shrink-0 animate-spin text-(--info) motion-reduce:animate-none"
              aria-hidden="true"
            />
            <span>正在分页核对节点共享授权清单，完成后将自动更新。</span>
          </div>
        ) : loadingList && rows === null ? (
          <InitialSkeleton label="正在读取节点独有授权清单" lines={3} />
        ) : rows === null ? (
          <div className="flex flex-wrap items-center justify-between gap-3 rounded-(--radius-control) border border-border-subtle bg-surface-muted/45 px-3.5 py-3 text-(length:--text-xs)">
            <div className="flex min-w-0 items-center gap-2 text-text-secondary">
              <ShieldAlert
                size={14}
                strokeWidth={1.75}
                className="shrink-0 text-warning"
                aria-hidden="true"
              />
              <span>
                {readError ? `授权清单读取失败：${readError}` : '尚未读取节点独有授权清单。'}
              </span>
            </div>
            <Button
              type="button"
              size="sm"
              variant="secondary"
              disabled={loadingList}
              onClick={() => setReloadTick((value) => value + 1)}
            >
              重新读取
            </Button>
          </div>
        ) : rows.length === 0 ? (
          <div className="flex items-center gap-2 rounded-(--radius-control) border border-border-subtle bg-surface-muted/45 px-3.5 py-3 text-(length:--text-xs) text-(--status-positive-text)">
            <Check size={14} strokeWidth={1.75} className="shrink-0" aria-hidden="true" />
            <span>节点与面板的共享授权记录已一致，无待撤销身份。</span>
          </div>
        ) : (
          <ul className="divide-y divide-border-subtle overflow-hidden rounded-(--radius-control) border border-border">
            {rows.map((row) => (
              <li
                key={row.grant_id}
                className="flex flex-wrap items-center justify-between gap-3 bg-surface px-3.5 py-3"
              >
                <div className="min-w-0 flex-1 space-y-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-(length:--text-sm) font-medium text-foreground wrap-anywhere">
                      {serviceNameById(row.service_id)}
                    </span>
                    <Badge tone="neutral" size="sm" className="tabular-nums">
                      版本 v{row.version}
                    </Badge>
                    {row.revoking && (
                      <Badge tone="info" size="sm">
                        等待撤销确认
                      </Badge>
                    )}
                  </div>
                  <div className="flex items-center gap-1.5 text-(length:--text-xs) text-text-secondary">
                    <span className="font-mono wrap-anywhere">{row.grant_id}</span>
                    <EndpointCopyButton
                      value={row.grant_id}
                      label="授权 ID"
                      ariaLabel={`复制授权 ID ${row.grant_id}`}
                    />
                  </div>
                </div>

                <Button
                  type="button"
                  size="sm"
                  variant="secondary"
                  disabled={!verified || row.revoking || saving}
                  onClick={() => setSelected(row)}
                >
                  <UserX size={14} strokeWidth={1.75} aria-hidden="true" />
                  {row.revoking ? '撤销任务执行中' : '撤销身份'}
                </Button>
              </li>
            ))}
          </ul>
        )}
      </div>

      <Dialog
        open={selected !== null}
        onOpenChange={(open) => {
          if (!open && !saving) setSelected(null);
        }}
      >
        <DialogContent
          data-subscription-management
          {...focus}
          title="撤销节点上的这个身份？"
          description={`服务“${selected ? serviceNameById(selected.service_id) : ''}”中的身份 ${selected?.grant_id ?? ''}（v${selected?.version ?? 0}）不在备份归属记录中。节点确认后，该身份的新建连接将被拒绝，已有会话继续传输。`}
          footer={
            <>
              <Button
                type="button"
                variant="secondary"
                disabled={saving}
                onClick={() => setSelected(null)}
              >
                取消
              </Button>
              <Button
                type="button"
                variant="danger"
                disabled={!verified}
                loading={saving}
                onClick={() => void revoke()}
              >
                <UserX size={15} strokeWidth={1.75} aria-hidden="true" />
                确认撤销身份
              </Button>
            </>
          }
        />
      </Dialog>
    </section>
  );
}
