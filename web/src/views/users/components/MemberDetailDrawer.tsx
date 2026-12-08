import { ArrowUpRight, Check, Copy, Save, Trash2, UserMinus } from 'lucide-react';
import { useEffect, useState } from 'react';
import { Link, useNavigate } from 'react-router';
import type { Session } from '@/api/auth';
import {
  type Account,
  changeUserRole,
  deleteDisabledUser,
  removeUser,
  restoreUser,
  type TeamRole,
} from '@/api/users';
import { Avatar } from '@/components/arc/avatar/avatar';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogClose, DialogContent } from '@/components/arc/dialog/dialog';
import { Drawer, DrawerClose, DrawerContent, useDrawerItem } from '@/components/arc/drawer/drawer';
import { useCopyFeedback } from '@/components/arc/lib/use-copy-feedback';
import { RadioGroup } from '@/components/arc/radio-group/radio-group';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import EngineAccess from '@/components/engine-access';
import { ROLE_DEFINITIONS, ROLE_RADIO_OPTIONS } from '../roles';
import LocalTimestamp from './LocalTimestamp';
import SubscriptionOwnership from './SubscriptionOwnership';

function useIsMobileViewport(): boolean {
  const [mobile, setMobile] = useState(false);

  useEffect(() => {
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return;
    const query = window.matchMedia('(max-width: 639px)');
    const sync = () => setMobile(query.matches);
    sync();
    query.addEventListener('change', sync);
    return () => query.removeEventListener('change', sync);
  }, []);

  return mobile;
}

export default function MemberDetailDrawer({
  account,
  open,
  session,
  isLastKnownAdmin,
  onOpenChange,
  onChanged,
  returnFocus,
}: {
  account: Account | null;
  open: boolean;
  session: Session;
  isLastKnownAdmin: boolean;
  onOpenChange: (open: boolean) => void;
  onChanged: () => Promise<void>;
  returnFocus?: () => void;
}) {
  const navigate = useNavigate();
  const { toast } = useToastStack();
  const { state: copyState, copy, reset: resetCopy } = useCopyFeedback();
  const isMobile = useIsMobileViewport();

  const item = useDrawerItem(account);
  const [draftRole, setDraftRole] = useState<TeamRole>(item?.role ?? 'viewer');
  const [pendingAction, setPendingAction] = useState<'role' | 'remove' | 'restore' | null>(null);
  const [confirmRemove, setConfirmRemove] = useState(false);

  useEffect(() => {
    if (account) {
      setDraftRole(account.role);
      setConfirmRemove(false);
      resetCopy();
    }
  }, [account, resetCopy]);

  const isSelf = item?.id === session.user.id;
  const isInvited = item?.status === 'invited';
  const disabled = item?.status === 'disabled';
  const active = item?.status === 'active';
  const roleDirty = Boolean(item && active && draftRole !== item.role);
  const roleMeta = item ? ROLE_DEFINITIONS[item.role] : null;

  function handleDrawerOpenChange(next: boolean) {
    if (!next && pendingAction !== null) return;
    if (!next) setConfirmRemove(false);
    onOpenChange(next);
  }

  async function handleCopyEmail() {
    if (!item?.email) return;
    const ok = await copy(item.email);
    toast({
      id: `member-email-copy-${item.id}`,
      type: ok ? 'success' : 'error',
      title: ok ? '已复制邮箱地址' : '未能访问剪贴板',
      description: ok ? item.email : '请手动选择并复制邮箱地址。',
    });
  }

  async function handleSaveRole() {
    if (!item || isInvited || !roleDirty || pendingAction !== null) return;
    setPendingAction('role');
    try {
      await changeUserRole(session, item.id, draftRole);
      onOpenChange(false);
      if (isSelf) {
        await navigate('/login', { replace: true });
        return;
      }
      toast({
        id: `member-role-updated-${item.id}`,
        type: 'success',
        title: `已将 ${item.username} 的角色调整为${ROLE_DEFINITIONS[draftRole].label}`,
        description: '该成员的旧会话已失效，需要重新登录。',
      });
      await onChanged();
    } catch (error) {
      toast({
        id: `member-role-error-${item.id}`,
        type: 'error',
        title: '未能更新角色',
        description: error instanceof Error ? error.message : '请稍后重试。',
      });
    } finally {
      setPendingAction(null);
    }
  }

  async function handleConfirmRemove() {
    if (!item || isSelf || pendingAction !== null) return;
    setPendingAction('remove');
    try {
      if (disabled) await deleteDisabledUser(session, item.id);
      else await removeUser(session, item.id);
      setConfirmRemove(false);
      onOpenChange(false);
      toast({
        id: `member-removed-${item.id}`,
        type: 'success',
        title: disabled
          ? `已删除账号 ${item.username}`
          : isInvited
            ? `已撤销 ${item.username} 的邀请`
            : `已停用账号 ${item.username}`,
        description: isInvited
          ? '一次性邀请链接已立即失效。'
          : '其登录会话已失效，历史操作保留在审计日志中。',
      });
      await onChanged();
    } catch (error) {
      toast({
        id: `member-remove-error-${item.id}`,
        type: 'error',
        title: isInvited ? '未能撤销邀请' : '未能移除成员',
        description: error instanceof Error ? error.message : '请稍后重试。',
      });
    } finally {
      setPendingAction(null);
    }
  }

  async function handleRestore() {
    if (!item || !disabled || pendingAction) return;
    setPendingAction('restore');
    try {
      await restoreUser(session, item.id);
      onOpenChange(false);
      toast({ id: `account-restore-${item.id}`, type: 'success', title: '已恢复账号' });
      await onChanged();
    } catch (error) {
      toast({
        id: `account-restore-${item.id}`,
        type: 'error',
        title: '未能恢复账号',
        description: error instanceof Error ? error.message : '请刷新后重试。',
      });
    } finally {
      setPendingAction(null);
    }
  }
  return (
    <>
      <Drawer open={open} onOpenChange={handleDrawerOpenChange}>
        <DrawerContent
          side={isMobile ? 'bottom' : 'right'}
          className={isMobile ? 'max-h-[min(88dvh,42rem)]' : undefined}
          title={item ? item.username : '成员详情'}
          titleDetail={item ? (isSelf ? '当前会话' : ROLE_DEFINITIONS[item.role].label) : undefined}
          description={item ? item.email || '未设置邮箱' : undefined}
          onCloseAutoFocus={(event) => {
            event.preventDefault();
            returnFocus?.();
          }}
          footer={
            item ? (
              <div className="flex flex-wrap items-center justify-end gap-2">
                {active && roleDirty ? (
                  <Button
                    type="button"
                    variant="secondary"
                    disabled={pendingAction !== null}
                    onClick={() => setDraftRole(item.role)}
                  >
                    重置选择
                  </Button>
                ) : (
                  <DrawerClose asChild>
                    <Button type="button" variant="secondary" disabled={pendingAction !== null}>
                      关闭
                    </Button>
                  </DrawerClose>
                )}
                {active && (
                  <Button
                    type="button"
                    loading={pendingAction === 'role'}
                    disabled={!roleDirty || pendingAction !== null}
                    onClick={() => void handleSaveRole()}
                  >
                    <Save size={16} strokeWidth={1.75} aria-hidden="true" />
                    保存角色
                  </Button>
                )}
              </div>
            ) : undefined
          }
        >
          {item && roleMeta && (
            <div className="space-y-6">
              <section aria-label="成员概览" className="space-y-4">
                <div className="flex items-center gap-3.5 rounded-(--radius-control) border-[1px] border-border-subtle bg-surface-muted/40 p-3.5">
                  <Avatar name={item.username} size="lg" />
                  <div className="min-w-0 flex-1 space-y-1.5">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <Badge size="sm" tone={roleMeta.tone} outline={roleMeta.outline}>
                        {roleMeta.label}
                      </Badge>
                      <Badge
                        size="sm"
                        tone={disabled ? 'neutral' : isInvited ? 'warning' : 'success'}
                        dot
                      >
                        {disabled ? '已停用' : isInvited ? '待接受邀请' : '已启用'}
                      </Badge>
                      {isSelf && (
                        <Badge size="sm" tone="info" outline>
                          当前账号
                        </Badge>
                      )}
                    </div>
                    <p className="text-(length:--text-xs) text-text-secondary wrap-anywhere">
                      {roleMeta.summary}
                    </p>
                  </div>
                </div>

                <dl className="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-4 gap-y-2.5 text-(length:--text-sm)">
                  <dt className="text-text-secondary">用户名</dt>
                  <dd className="min-w-0 font-medium text-foreground wrap-anywhere">
                    {item.username}
                  </dd>

                  <dt className="text-text-secondary">邮箱</dt>
                  <dd className="flex min-w-0 items-center gap-1.5 text-foreground">
                    <span className="min-w-0 wrap-anywhere">{item.email || '未设置'}</span>
                    {item.email && (
                      <button
                        type="button"
                        aria-label={`复制 ${item.username} 的邮箱`}
                        onClick={() => void handleCopyEmail()}
                        className="inline-flex size-7 shrink-0 items-center justify-center rounded-(--radius-control) text-text-muted transition-colors hover:bg-surface-muted hover:text-foreground"
                      >
                        {copyState === 'copied' ? (
                          <Check
                            size={14}
                            strokeWidth={1.75}
                            className="text-success"
                            aria-hidden="true"
                          />
                        ) : (
                          <Copy size={14} strokeWidth={1.75} aria-hidden="true" />
                        )}
                      </button>
                    )}
                  </dd>

                  <dt className="text-text-secondary">账号 ID</dt>
                  <dd className="min-w-0 font-mono text-(length:--text-xs) text-text-secondary select-text wrap-anywhere">
                    {item.id}
                  </dd>

                  {isInvited && item.expires_at && (
                    <>
                      <dt className="text-text-secondary">有效期至</dt>
                      <dd className="min-w-0 text-foreground">
                        <LocalTimestamp value={item.expires_at} />
                      </dd>
                    </>
                  )}
                </dl>
              </section>

              {open && active && item.role !== 'admin' && (
                <EngineAccess
                  key={item.id}
                  session={session}
                  scope="users"
                  id={item.id}
                  role={item.role}
                />
              )}
              {open && !isInvited && (
                <SubscriptionOwnership key={item.id} session={session} account={item} />
              )}
              {!disabled && (
                <section aria-label="角色分配" className="space-y-3 border-t border-border pt-5">
                  {isInvited ? (
                    <div className="space-y-1.5">
                      <h3 className="text-(length:--text-sm) font-medium text-foreground">
                        邀请状态说明
                      </h3>
                      <p className="text-(length:--text-xs) leading-relaxed text-text-secondary">
                        受邀成员尚未完成注册，接受邀请前不支持修改角色。一次性邀请链接仅在创建时展示一次，如需调整角色或重新发送链接，请先撤销当前邀请再重新创建。
                      </p>
                    </div>
                  ) : (
                    <>
                      <RadioGroup
                        label="调整实例角色"
                        value={draftRole}
                        onValueChange={(value) => setDraftRole(value as TeamRole)}
                        options={ROLE_RADIO_OPTIONS}
                      />
                      <p className="text-(length:--text-xs) leading-relaxed text-text-secondary">
                        {isSelf && roleDirty
                          ? '修改当前账号角色后，系统将立即结束当前会话并跳转至登录页。'
                          : isLastKnownAdmin && draftRole !== 'admin'
                            ? '当前列表仅检测到一位管理员。系统至少保留一名已启用的管理员，不能降级最后一位管理员。'
                            : '保存角色变更后，该成员的活跃登录会话将立即失效并需重新登录。'}
                      </p>
                    </>
                  )}
                </section>
              )}

              <section aria-label="账号管理" className="space-y-3 border-t border-border pt-5">
                {isSelf ? (
                  <>
                    <h3 className="text-(length:--text-sm) font-medium text-foreground">
                      当前账号安全
                    </h3>
                    <p className="text-(length:--text-xs) leading-relaxed text-text-secondary">
                      当前正在使用的账号无法自行移除。如需修改密码、管理通行密钥或查看活跃会话，请前往安全设置。
                    </p>
                    <div>
                      <Link
                        to="/settings?tab=security"
                        onClick={() => onOpenChange(false)}
                        className="inline-flex items-center gap-1 text-(length:--text-sm) font-medium text-accent hover:underline"
                      >
                        前往安全设置
                        <ArrowUpRight size={15} strokeWidth={1.75} aria-hidden="true" />
                      </Link>
                    </div>
                  </>
                ) : (
                  <>
                    <h3 className="text-(length:--text-sm) font-medium text-foreground">
                      {disabled ? '删除账号' : isInvited ? '撤销邀请' : '停用账号'}
                    </h3>
                    <p className="text-(length:--text-xs) leading-relaxed text-text-secondary">
                      {disabled
                        ? '恢复后可凭原有凭据重新登录。如账号名下仍有订阅，永久删除前请先移交订阅。'
                        : isInvited
                          ? '撤销后一次性邀请链接将立即失效，受邀人无法再通过此链接注册。'
                          : '移除后该成员的活跃会话将立即失效，无法再登录控制台；其历史操作记录仍保留在审计日志中。'}
                    </p>
                    <div>
                      {disabled && (
                        <Button
                          type="button"
                          loading={pendingAction === 'restore'}
                          disabled={pendingAction !== null}
                          onClick={() => void handleRestore()}
                        >
                          恢复账号
                        </Button>
                      )}
                      <Button
                        type="button"
                        variant="danger"
                        disabled={pendingAction !== null}
                        onClick={() => setConfirmRemove(true)}
                      >
                        <UserMinus size={16} strokeWidth={1.75} aria-hidden="true" />
                        {disabled ? '删除账号' : isInvited ? '撤销邀请' : '停用账号'}
                      </Button>
                    </div>
                  </>
                )}
              </section>
            </div>
          )}
        </DrawerContent>
      </Drawer>

      <Dialog
        open={confirmRemove}
        onOpenChange={(next) => {
          if (!next && pendingAction === 'remove') return;
          setConfirmRemove(next);
        }}
      >
        <DialogContent
          title={
            item
              ? disabled
                ? `永久删除账号 ${item.username}？`
                : isInvited
                  ? `撤销 ${item.username} 的邀请？`
                  : `停用账号 ${item.username}？`
              : '确认移除？'
          }
          description={
            disabled
              ? '用户名将被释放，登录凭据会被删除，账号无法恢复。'
              : isInvited
                ? '邀请链接将立即失效，对方无法再通过该链接注册账号。'
                : '该成员的登录会话会立即失效并失去控制台访问权限，历史操作记录保留在审计日志中。'
          }
          footer={
            <>
              <DialogClose asChild>
                <Button type="button" variant="secondary" disabled={pendingAction === 'remove'}>
                  取消
                </Button>
              </DialogClose>
              <Button
                type="button"
                variant="danger"
                loading={pendingAction === 'remove'}
                onClick={() => void handleConfirmRemove()}
              >
                <Trash2 size={16} strokeWidth={1.75} aria-hidden="true" />
                {disabled ? '永久删除账号' : isInvited ? '确认撤销' : '停用账号'}
              </Button>
            </>
          }
        />
      </Dialog>
    </>
  );
}
