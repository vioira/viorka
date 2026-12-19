import { useState } from 'react';
import type { Session } from '@/api/auth';
import { addMemberGrant, type MemberDetail } from '@/api/members';
import type { SubscriptionService } from '@/api/subscriptions';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import InitialSkeleton from '@/components/initial-skeleton';
import ScrollListEnd from '@/components/scroll-list-end';
import { PickerSearch } from '@/components/scroll-picker';
import {
  candidateEndpoint,
  candidateType,
  connectivityLabel,
  serviceRefKey,
  subscriptionServiceTitle,
  unavailableReasonLabel,
} from './service-meta';
import { useServiceCandidates } from './useServiceCandidates';

interface Props {
  open: boolean;
  member: MemberDetail;
  session: Session;
  onClose: () => void;
  returnFocus: () => void;
  onAdded: (updated: MemberDetail) => void;
}

export default function MemberServicePickerDialog({
  open,
  member,
  session,
  onClose,
  returnFocus,
  onAdded,
}: Props) {
  const { toast } = useToastStack();
  const [query, setQuery] = useState('');
  const [busyKey, setBusyKey] = useState<string | null>(null);

  const list = useServiceCandidates(open, query);
  const existingKeys = new Set((member.subscription?.services ?? []).map(serviceRefKey));

  function close() {
    if (busyKey) return;
    setQuery('');
    onClose();
  }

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
        title: `已提交 ${subscriptionServiceTitle(svc)} 授权`,
        description: svc.shared_users ? '等待节点确认个人凭据。' : '服务已加入个人订阅。',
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
        if (!next) close();
      }}
    >
      <DialogContent
        title={`为 ${member.username} 添加服务`}
        description="选择 sing-box 共享入口时，应用授权会断开该实例的现有连接。"
        onCloseAutoFocus={(event) => {
          event.preventDefault();
          returnFocus();
        }}
        className="max-w-xl"
        footer={
          <Button type="button" variant="secondary" disabled={Boolean(busyKey)} onClick={close}>
            完成
          </Button>
        }
      >
        <div className="space-y-3">
          <PickerSearch
            label="搜索服务"
            placeholder="搜索服务名、节点或引擎"
            value={query}
            onValueChange={setQuery}
          />

          {list.items === null && list.loading ? (
            <InitialSkeleton label="正在读取可选服务" lines={4} />
          ) : !list.items ? (
            <ScrollListEnd list={list} />
          ) : list.items.length === 0 ? (
            <p className="py-8 text-center text-(length:--text-sm) text-text-secondary">
              {query.trim()
                ? '没有匹配的服务'
                : '没有可选服务。请先在节点或代理服务页发布至少一个入口。'}
            </p>
          ) : (
            <ul
              aria-label="可选服务"
              aria-busy={list.loading}
              tabIndex={list.hasMore ? 0 : undefined}
              className="overscroll-contain max-h-80 divide-y divide-border-subtle overflow-y-auto rounded-(--radius-control) border-[1px] border-border"
            >
              {list.items.map((svc) => {
                const key = serviceRefKey(svc);
                const already = existingKeys.has(key);
                const pending = busyKey === key;
                return (
                  <li key={key} className="flex items-start justify-between gap-3 px-3.5 py-3">
                    <div className="min-w-0 flex-1 space-y-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="wrap-anywhere text-(length:--text-sm) font-medium">
                          {subscriptionServiceTitle(svc)}
                        </span>
                        <Badge size="sm" tone="neutral">
                          {candidateType(svc)}
                        </Badge>
                      </div>
                      <p className="wrap-anywhere font-mono text-(length:--text-xs) text-text-secondary tabular-nums">
                        {candidateEndpoint(svc)}
                      </p>
                      <p className="text-(length:--text-xs) tabular-nums text-text-secondary">
                        {connectivityLabel(svc)}
                      </p>
                      {svc.status !== 'available' && svc.reason && (
                        <p className="text-(length:--text-xs) text-(--status-warning-text)">
                          {unavailableReasonLabel(svc.reason, svc.probe_detail)}
                        </p>
                      )}
                    </div>
                    <Button
                      type="button"
                      size="sm"
                      variant={already || svc.selectable === false ? 'secondary' : 'primary'}
                      disabled={already || svc.selectable === false || Boolean(busyKey)}
                      loading={pending}
                      onClick={() => void addService(svc)}
                    >
                      {already ? '已关联' : svc.selectable === false ? '暂不可添加' : '添加服务'}
                    </Button>
                  </li>
                );
              })}
              <ScrollListEnd as="li" list={list} />
            </ul>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
