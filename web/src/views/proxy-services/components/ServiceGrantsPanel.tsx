import { KeyRound, Plus, UserPlus, X } from 'lucide-react';
import { useCallback, useEffect, useRef, useState } from 'react';
import { Link, useNavigation } from 'react-router';
import type { Session } from '@/api/auth';
import {
  addMemberGrant,
  getMemberGrantLink,
  listMembers,
  type MemberSummary,
  removeMemberGrant,
  rotateMemberGrant,
} from '@/api/members';
import {
  listProxyServiceGrants,
  type ServiceGrants,
  type ServiceGrantUser,
} from '@/api/proxy-services';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import GrantConnectionActions from '@/components/engine-connections/GrantConnectionActions';
import InitialSkeleton from '@/components/initial-skeleton';
import { RefreshButton } from '@/components/refresh-button';
import ScrollListEnd from '@/components/scroll-list-end';
import { PickerSearch } from '@/components/scroll-picker';
import { optionId, useScrollList } from '@/hooks/use-scroll-list';
import { formatBytes } from '@/utils/byte-units';
import {
  grantStatusBadge,
  unavailableReasonLabel,
} from '@/views/subscriptions/components/service-meta';
import type { ServiceRow } from '../service-data';

type ConfirmAction =
  | { kind: 'rotate'; user: ServiceGrantUser }
  | { kind: 'revoke'; user: ServiceGrantUser };

export default function ServiceGrantsPanel({
  row,
  session,
  live,
}: {
  row: ServiceRow;
  session: Session;
  live: boolean;
}) {
  const { toast, dismiss } = useToastStack();
  const navigation = useNavigation();
  const [data, setData] = useState<ServiceGrants | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadFailed, setLoadFailed] = useState(false);
  const [busy, setBusy] = useState(false);
  const locked = !live || loading || loadFailed || busy || navigation.state !== 'idle';
  const [confirm, setConfirm] = useState<ConfirmAction | null>(null);

  const [addOpen, setAddOpen] = useState(false);
  const [memberQuery, setMemberQuery] = useState('');
  const search = memberQuery.trim();
  const fetchMembers = useCallback(
    (index: number, signal: AbortSignal, size: number) =>
      listMembers(search, 'all', index, size, signal),
    [search],
  );
  const memberList = useScrollList({
    enabled: addOpen,
    fetchPage: fetchMembers,
    keyOf: optionId,
    debounceMs: 200,
    errorTitle: '未能读取订阅用户',
  });
  const batched = row.engine.name === 'sing-box';
  const restartImpact = '认证名单变更会合批应用并重启，同一 sing-box 实例上的现有连接会断开。';

  const abortRef = useRef<AbortController | null>(null);
  const linkRequest = useRef<AbortController | null>(null);

  const loadGrants = useCallback(async () => {
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    setLoading(true);
    dismiss(`service-grants-${row.id}`);
    try {
      const result = await listProxyServiceGrants(row.engine.id, row.service.id, controller.signal);
      if (!controller.signal.aborted) {
        setData(result);
        setLoadFailed(false);
      }
    } catch (error) {
      if (!controller.signal.aborted) {
        setLoadFailed(true);
        toast({
          id: `service-grants-${row.id}`,
          type: 'error',
          title: '未能读取授权客户',
          description: error instanceof Error ? error.message : '请刷新重试。',
        });
      }
    } finally {
      if (!controller.signal.aborted) setLoading(false);
    }
  }, [row.engine.id, row.service.id, row.id, toast, dismiss]);

  useEffect(() => {
    void loadGrants();
    return () => abortRef.current?.abort();
  }, [loadGrants]);

  function openAddDialog() {
    setMemberQuery('');
    setAddOpen(true);
  }

  async function grantToMember(member: MemberSummary) {
    if (busy) return;
    setBusy(true);
    try {
      await addMemberGrant(session, member.id, {
        node_id: row.node.id,
        engine_id: row.engine.id,
        service_id: row.service.id,
      });
      toast({
        id: `service-grant-add-${member.id}`,
        type: 'success',
        title: `已为 ${member.username} 提交开户`,
        description: batched ? '订阅将在节点确认授权和计量后更新。' : '等待节点确认个人凭据。',
      });
      setAddOpen(false);
      await loadGrants();
    } catch (error) {
      toast({
        id: `service-grant-add-${member.id}`,
        type: 'error',
        title: '未能开通此服务',
        description: error instanceof Error ? error.message : '请检查服务发布与权限状态后重试。',
      });
    } finally {
      setBusy(false);
    }
  }

  async function runConfirm() {
    if (!confirm || busy) return;
    setBusy(true);
    try {
      if (confirm.kind === 'rotate') {
        await rotateMemberGrant(
          session,
          confirm.user.user_id,
          row.engine.id,
          row.service.id,
          confirm.user.grant_version,
        );
        toast({
          id: `service-grant-rotate-${confirm.user.user_id}`,
          type: 'success',
          title: `已提交 ${confirm.user.username} 的凭据轮换`,
        });
      } else {
        await removeMemberGrant(session, confirm.user.user_id, row.engine.id, row.service.id);
        toast({
          id: `service-grant-revoke-${confirm.user.user_id}`,
          type: 'success',
          title: `已提交 ${confirm.user.username} 的授权撤销`,
          description: batched ? '订阅已停止分发此入口，等待节点撤销和尾量结算。' : undefined,
        });
      }
      setConfirm(null);
      await loadGrants();
    } catch (error) {
      toast({
        id: 'service-grant-action-error',
        type: 'error',
        title: '操作未完成',
        description: error instanceof Error ? error.message : '请刷新重试。',
      });
    } finally {
      setBusy(false);
    }
  }

  const existingIds = new Set((data?.items ?? []).map((u) => u.user_id));

  return (
    <div className="space-y-4">
      {data && !data.shared_users_capable && (
        <div className="space-y-1 rounded-(--radius-control) border-[1px] border-(--warning) bg-(--warning-muted) p-3.5 text-(length:--text-xs)">
          <p className="font-medium text-foreground">此入口不支持共享开户</p>
          <p className="text-text-secondary">
            {data.shared_users_unsupported_reason || '此组合仅支持服务级凭据。'}
          </p>
        </div>
      )}

      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-(length:--text-xs) text-text-secondary">
          {data?.shared_users_capable
            ? batched
              ? restartImpact
              : '开户与撤销使用在线增量通道。'
            : '下方列出当前引用此服务的普通用户。'}
        </p>
        <div className="flex flex-wrap items-center gap-2">
          {session.user.role === 'admin' && (
            <Link
              className="text-(length:--text-xs) text-(--accent-strong) hover:underline focus-visible:underline"
              to={`/nodes/${encodeURIComponent(row.node.id)}?tab=health#meter-health`}
            >
              查看节点计量
            </Link>
          )}
          <RefreshButton
            label="刷新服务授权"
            size="sm"
            loading={loading}
            disabled={loading || busy || !live}
            onClick={() => void loadGrants()}
          />
          {data?.shared_users_capable && (
            <Button type="button" size="sm" disabled={locked} onClick={openAddDialog}>
              <Plus size={14} strokeWidth={1.75} aria-hidden="true" />
              为用户开通
            </Button>
          )}
        </div>
      </div>

      {data === null && loading ? (
        <InitialSkeleton label="正在读取授权客户" lines={4} />
      ) : !data ? null : !data.items.length ? (
        <div className="space-y-1 rounded-(--radius-control) border-[1px] border-dashed border-border p-6 text-center">
          <p className="text-(length:--text-sm) font-medium text-foreground">当前零授权客户</p>
          <p className="text-(length:--text-xs) text-text-secondary">
            {row.runtime === '运行中' && row.shared_users_capable
              ? '首位用户的个人凭据生效后即可连接。'
              : '尚未有普通用户关联此服务。'}
          </p>
        </div>
      ) : (
        <ul className="divide-y divide-border-subtle rounded-(--radius-control) border-[1px] border-border bg-background">
          {data.items.map((item) => {
            const withdrawing = item.reason === 'grant_withdraw_pending';
            const { label, tone } = grantStatusBadge(
              item.status,
              item.reason,
              batched ? '已生效' : '已确认',
              batched ? '待应用' : '待确认',
            );
            return (
              <li key={item.user_id} className="space-y-2 p-3.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex min-w-0 flex-wrap items-center gap-2">
                    <Link
                      to={`/subscriptions/members/${encodeURIComponent(item.user_id)}`}
                      className="truncate text-(length:--text-sm) font-medium text-(--accent-strong) hover:underline"
                    >
                      {item.username}
                    </Link>
                    {item.shared_users && Boolean(item.grant_version) && (
                      <Badge size="sm" tone="neutral" className="tabular-nums">
                        凭据 v{item.grant_version}
                      </Badge>
                    )}
                    {item.disabled && (
                      <Badge size="sm" tone="danger">
                        已禁用
                      </Badge>
                    )}
                    {item.subscription_revoked && !withdrawing && (
                      <Badge size="sm" tone="warning">
                        订阅链接已吊销
                      </Badge>
                    )}
                    {item.meter_gap && (
                      <Badge size="sm" tone="neutral">
                        部分用量未知
                      </Badge>
                    )}
                  </div>
                  <Badge role="status" tone={tone} className="shrink-0">
                    {label}
                  </Badge>
                </div>

                {(item.status !== 'available' || item.meter_sampled_at || item.used_bytes > 0) && (
                  <p className="text-(length:--text-xs) tabular-nums text-text-secondary">
                    {item.status !== 'available' && unavailableReasonLabel(item.reason)}
                    {(item.meter_sampled_at || item.used_bytes > 0) && (
                      <>
                        {item.status !== 'available' && '，'}已观测 {formatBytes(item.used_bytes)}
                        {item.meter_sampled_at &&
                          `，最近计量 ${new Date(item.meter_sampled_at).toLocaleString()}`}
                      </>
                    )}
                  </p>
                )}

                <div className="grid grid-cols-2 gap-2">
                  {item.shared_users &&
                    item.status === 'available' &&
                    !item.disabled &&
                    !item.subscription_revoked && (
                      <GrantConnectionActions
                        key={item.grant_version}
                        name={`${item.username} / ${row.name}`}
                        disabled={locked || addOpen || !!confirm}
                        requestRef={linkRequest}
                        loadLink={(signal) =>
                          getMemberGrantLink(
                            session,
                            item.user_id,
                            row.engine.id,
                            row.service.id,
                            signal,
                          )
                        }
                      />
                    )}
                  {!withdrawing && item.shared_users && Boolean(item.grant_version) && (
                    <Button
                      type="button"
                      size="sm"
                      variant="secondary"
                      disabled={locked}
                      onClick={() => setConfirm({ kind: 'rotate', user: item })}
                    >
                      <KeyRound size={13} strokeWidth={1.75} aria-hidden="true" />
                      轮换凭据
                    </Button>
                  )}
                  {!withdrawing && (
                    <Button
                      type="button"
                      size="sm"
                      variant="ghost"
                      disabled={locked}
                      onClick={() => setConfirm({ kind: 'revoke', user: item })}
                    >
                      <X size={13} strokeWidth={1.75} aria-hidden="true" />
                      撤销授权
                    </Button>
                  )}
                </div>
              </li>
            );
          })}
        </ul>
      )}

      {/* Add User Dialog */}
      <Dialog
        open={addOpen}
        onOpenChange={(open) => {
          if (!busy) setAddOpen(open);
        }}
      >
        <DialogContent
          title={`为 ${row.name} 开通客户`}
          description={
            batched ? `将为所选用户生成个人凭据。${restartImpact}` : '将为所选用户生成独立 UUID。'
          }
          footer={
            <Button
              type="button"
              variant="secondary"
              disabled={busy}
              onClick={() => setAddOpen(false)}
            >
              关闭
            </Button>
          }
        >
          <div className="space-y-3">
            <PickerSearch
              label="搜索订阅用户"
              placeholder="搜索用户名或邮箱"
              value={memberQuery}
              onValueChange={setMemberQuery}
            />
            {!memberList.items && memberList.loading ? (
              <InitialSkeleton label="正在读取订阅用户" lines={3} />
            ) : !memberList.items ? (
              <ScrollListEnd list={memberList} />
            ) : memberList.items.length === 0 ? (
              <p className="py-6 text-center text-(length:--text-sm) text-text-secondary">
                {memberQuery.trim() ? '没有匹配的订阅用户' : '暂无订阅用户'}
              </p>
            ) : (
              <ul
                aria-label="可授权用户"
                aria-busy={memberList.loading}
                tabIndex={memberList.hasMore ? 0 : undefined}
                className="max-h-72 overscroll-contain divide-y divide-border-subtle overflow-y-auto rounded-(--radius-control) border-[1px] border-border"
              >
                {memberList.items.map((m) => {
                  const already = existingIds.has(m.id);
                  return (
                    <li
                      key={m.id}
                      className="flex items-center justify-between gap-3 px-3.5 py-2.5"
                    >
                      <div className="min-w-0">
                        <p className="truncate text-(length:--text-sm) font-medium">{m.username}</p>
                        <p className="text-(length:--text-xs) text-text-secondary">
                          {m.disabled
                            ? '账号已禁用'
                            : m.has_subscription
                              ? '已有个人订阅'
                              : '将自动开通个人订阅'}
                        </p>
                      </div>
                      <Button
                        type="button"
                        size="sm"
                        variant={already || m.disabled ? 'secondary' : 'primary'}
                        disabled={already || m.disabled || busy}
                        loading={busy}
                        onClick={() => void grantToMember(m)}
                      >
                        <UserPlus size={13} strokeWidth={1.75} aria-hidden="true" />
                        {already ? '已授权' : m.disabled ? '已禁用' : '在线开户'}
                      </Button>
                    </li>
                  );
                })}
                <ScrollListEnd as="li" list={memberList} />
              </ul>
            )}
          </div>
        </DialogContent>
      </Dialog>

      {/* Confirm Dialog */}
      <Dialog
        open={confirm !== null}
        onOpenChange={(open) => {
          if (!open && !busy) setConfirm(null);
        }}
      >
        {confirm && (
          <DialogContent
            title={
              confirm.kind === 'rotate'
                ? `轮换 ${confirm.user.username} 的个人凭据？`
                : `撤销 ${confirm.user.username} 在 ${row.name} 的授权？`
            }
            description={
              batched
                ? `将停止向该用户分发当前凭据。${restartImpact}`
                : confirm.kind === 'rotate'
                  ? '节点确认后旧凭据新建连接将被拒绝，已建立会话可自然传输至结束，不影响同节点其他客户。'
                  : '将立即从该用户的个人订阅中移除此服务并在节点撤销其个人凭据。'
            }
            footer={
              <>
                <Button
                  type="button"
                  variant="secondary"
                  disabled={busy}
                  onClick={() => setConfirm(null)}
                >
                  取消
                </Button>
                <Button
                  type="button"
                  variant="danger"
                  loading={busy}
                  onClick={() => void runConfirm()}
                >
                  {confirm.kind === 'rotate' ? '确认轮换' : '确认撤销'}
                </Button>
              </>
            }
          />
        )}
      </Dialog>
    </div>
  );
}
