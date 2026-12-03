import { useCallback, useState } from 'react';
import type { Session } from '@/api/auth';
import { addMemberGrant, listMemberServiceCandidates, type MemberDetail } from '@/api/members';
import type { SubscriptionService } from '@/api/subscriptions';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { SearchField } from '@/components/arc/search-field/search-field';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import InitialSkeleton from '@/components/initial-skeleton';
import { serviceRefKey, unavailableReasonLabel } from './service-meta';
import { useSubscriptionPages } from './useSubscriptionPages';

interface Props {
  open: boolean;
  member: MemberDetail;
  session: Session;
  onClose: () => void;
  onAdded: (updated: MemberDetail) => void;
}

export default function MemberServicePickerDialog({
  open,
  member,
  session,
  onClose,
  onAdded,
}: Props) {
  const { toast } = useToastStack();
  const [query, setQuery] = useState('');
  const [busyKey, setBusyKey] = useState<string | null>(null);

  const search = query.trim();
  const request = useCallback(
    (after: string, signal: AbortSignal) => listMemberServiceCandidates(after, search, signal),
    [search],
  );
  const page = useSubscriptionPages(
    open ? search : '__closed__',
    request,
    'member-add-service',
    '未能读取可选服务',
  );
  const candidates = open ? (page.items ?? []) : [];
  const existingKeys = new Set((member.subscription?.services ?? []).map(serviceRefKey));

  async function addService(svc: SubscriptionService) {
    const key = serviceRefKey(svc);
    if (busyKey) return;
    setBusyKey(key);
    try {
      const updated = await addMemberGrant(session, member.id, {
        node_id: svc.node_id,
        engine_id: svc.engine_id,
        service_id: svc.service_id,
      });
      toast({
        id: `member-grant-add-${key}`,
        type: 'success',
        title: `已提交 ${svc.service_name || svc.service_id} 授权`,
        description: svc.shared_users ? '等待节点确认个人凭据。' : '服务已加入个人订阅导出列表。',
      });
      onAdded(updated);
    } catch (error) {
      toast({
        id: `member-grant-add-${key}`,
        type: 'error',
        title: '未能添加服务',
        description: error instanceof Error ? error.message : '请核对服务状态后重试。',
      });
    } finally {
      setBusyKey(null);
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next && !busyKey) onClose();
      }}
    >
      <DialogContent
        title={`为 ${member.username} 添加服务`}
        description="选择 sing-box 共享入口时，应用授权会断开该实例的现有连接。"
        className="max-w-xl"
        footer={
          <Button type="button" variant="secondary" disabled={Boolean(busyKey)} onClick={onClose}>
            完成
          </Button>
        }
      >
        <div className="space-y-3">
          <SearchField
            label="搜索服务"
            hideLabel
            placeholder="搜索服务名、节点或引擎"
            value={query}
            onValueChange={setQuery}
          />

          {page.items === null && page.loading ? (
            <InitialSkeleton label="正在读取可选服务" lines={4} />
          ) : candidates.length === 0 ? (
            <p className="py-8 text-center text-(length:--text-sm) text-text-secondary">
              没有可选服务。请先在节点或代理服务页发布至少一个入口。
            </p>
          ) : (
            <ul className="max-h-80 divide-y divide-border-subtle overflow-y-auto rounded-(--radius-control) border-[1px] border-border">
              {candidates.map((svc) => {
                const key = serviceRefKey(svc);
                const already = existingKeys.has(key);
                const pending = busyKey === key;
                return (
                  <li key={key} className="flex items-start justify-between gap-3 px-3.5 py-3">
                    <div className="min-w-0 flex-1 space-y-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="break-all text-(length:--text-sm) font-medium">
                          {svc.service_name || svc.service_id}
                        </span>
                        <Badge size="sm" tone={svc.shared_users ? 'success' : 'neutral'}>
                          {svc.shared_users ? '共享独立凭据' : '服务级凭据'}
                        </Badge>
                      </div>
                      <p className="break-all font-mono text-(length:--text-xs) text-text-secondary tabular-nums">
                        {svc.node_name || svc.node_id} / {svc.engine}
                        {svc.public_host ? ` / ${svc.public_host}:${svc.public_port}` : ''}
                      </p>
                      {svc.status !== 'available' && svc.reason && (
                        <p className="text-(length:--text-xs) text-(--warning)">
                          {unavailableReasonLabel(svc.reason)}
                        </p>
                      )}
                    </div>
                    <Button
                      type="button"
                      size="sm"
                      variant={already ? 'secondary' : 'primary'}
                      disabled={already || Boolean(busyKey)}
                      loading={pending}
                      onClick={() => void addService(svc)}
                    >
                      {already ? '已关联' : '在线开通'}
                    </Button>
                  </li>
                );
              })}
            </ul>
          )}

          {page.cursor && (
            <div className="flex justify-center pt-1">
              <Button
                type="button"
                size="sm"
                variant="secondary"
                disabled={page.loading}
                onClick={() => void page.load(page.cursor)}
              >
                加载更多服务
              </Button>
            </div>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
