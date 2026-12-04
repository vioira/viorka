import { Check, Copy, UserPlus } from 'lucide-react';
import { useId, useState } from 'react';
import type { Session } from '@/api/auth';
import { inviteUser, type TeamRole } from '@/api/users';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogClose, DialogContent, DialogTrigger } from '@/components/arc/dialog/dialog';
import { Input } from '@/components/arc/input/input';
import { useCopyFeedback } from '@/components/arc/lib/use-copy-feedback';
import { RadioGroup } from '@/components/arc/radio-group/radio-group';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { ROLE_DEFINITIONS, ROLE_RADIO_OPTIONS } from '../roles';
import LocalTimestamp from './LocalTimestamp';

interface CreatedInvite {
  username: string;
  email: string;
  role: TeamRole;
  link: string;
  expiresAt: string;
}

export default function InviteUser({
  session,
  onCreated,
}: {
  session: Session;
  onCreated: () => Promise<void>;
}) {
  const dialogFormId = useId();
  const { toast } = useToastStack();
  const { state: copyState, copy, reset: resetCopy } = useCopyFeedback();

  const [open, setOpen] = useState(false);
  const [name, setName] = useState('');
  const [email, setEmail] = useState('');
  const [role, setRole] = useState<TeamRole>('operator');
  const [pending, setPending] = useState(false);
  const [created, setCreated] = useState<CreatedInvite | null>(null);

  function handleOpenChange(next: boolean) {
    if (!next && pending) return;
    setOpen(next);
    if (!next) {
      setCreated(null);
      resetCopy();
    }
  }

  async function handleSubmit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (pending) return;
    const trimmedName = name.trim();
    const trimmedEmail = email.trim();
    if (!trimmedName || !trimmedEmail) {
      toast({
        id: 'invite-user-validation',
        type: 'error',
        title: '请填写完整的用户信息',
        description: '用户名与邮箱均不能为空。',
      });
      return;
    }
    setPending(true);
    try {
      const invite = await inviteUser(session, trimmedName, trimmedEmail, role);
      setCreated({
        username: trimmedName,
        email: trimmedEmail,
        role,
        link: `${window.location.origin}/accept-invitation#${invite.token}`,
        expiresAt: invite.expires_at,
      });
      setName('');
      setEmail('');
      setRole('operator');
      toast({
        id: 'invite-user-created',
        type: 'success',
        title: `已创建 ${trimmedName} 的邀请链接`,
        description: '请及时复制并安全交付给对方。',
      });
      await onCreated();
    } catch (error) {
      toast({
        id: 'invite-user-error',
        type: 'error',
        title: '未能创建邀请',
        description: error instanceof Error ? error.message : '请检查输入信息后重试。',
      });
    } finally {
      setPending(false);
    }
  }

  async function handleCopyLink() {
    if (!created) return;
    const ok = await copy(created.link);
    toast({
      id: 'invite-link-copy',
      type: ok ? 'success' : 'error',
      title: ok ? '已复制邀请链接' : '未能访问剪贴板',
      description: ok ? '链接在 24 小时内有效且仅可使用一次。' : '请选中上方链接后手动复制。',
    });
  }

  const createdRoleMeta = created ? ROLE_DEFINITIONS[created.role] : null;

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogTrigger asChild>
        <Button type="button" disabled={session.user.role !== 'admin'}>
          <UserPlus size={16} strokeWidth={1.75} aria-hidden="true" />
          邀请用户
        </Button>
      </DialogTrigger>
      <DialogContent
        title={created ? '邀请链接已生成' : '邀请团队成员'}
        description={
          created
            ? '一次性链接仅在本次弹窗中展示，请复制后安全发送给受邀成员。'
            : '创建 24 小时内有效的一次性邀请链接，由受邀人自行设置登录密码。'
        }
        footer={
          created ? (
            <>
              <DialogClose asChild>
                <Button type="button" variant="secondary">
                  完成
                </Button>
              </DialogClose>
              <Button type="button" onClick={() => void handleCopyLink()}>
                {copyState === 'copied' ? (
                  <Check size={16} strokeWidth={1.75} aria-hidden="true" />
                ) : (
                  <Copy size={16} strokeWidth={1.75} aria-hidden="true" />
                )}
                {copyState === 'copied' ? '已复制链接' : '复制邀请链接'}
              </Button>
            </>
          ) : (
            <>
              <DialogClose asChild>
                <Button type="button" variant="secondary" disabled={pending}>
                  取消
                </Button>
              </DialogClose>
              <Button type="submit" loading={pending} form={dialogFormId}>
                <UserPlus size={16} strokeWidth={1.75} aria-hidden="true" />
                创建邀请
              </Button>
            </>
          )
        }
      >
        {created && createdRoleMeta ? (
          <div className="space-y-4">
            <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2.5 rounded-(--radius-control) border-[1px] border-border bg-surface-muted/50 p-3.5 text-(length:--text-sm)">
              <dt className="text-text-secondary">用户名</dt>
              <dd className="min-w-0 font-medium text-foreground wrap-anywhere">
                {created.username}
              </dd>
              <dt className="text-text-secondary">邮箱</dt>
              <dd className="min-w-0 text-foreground wrap-anywhere">{created.email}</dd>
              <dt className="text-text-secondary">分配角色</dt>
              <dd>
                <Badge size="sm" tone={createdRoleMeta.tone} outline={createdRoleMeta.outline}>
                  {createdRoleMeta.label}
                </Badge>
              </dd>
              {created.expiresAt && (
                <>
                  <dt className="text-text-secondary">有效期至</dt>
                  <dd className="text-foreground">
                    <LocalTimestamp value={created.expiresAt} />
                  </dd>
                </>
              )}
            </dl>
            <Input
              label="一次性邀请链接"
              readOnly
              value={created.link}
              onFocus={(event) => event.currentTarget.select()}
              description="关闭弹窗后链接将清除，如需重新获取请先撤销邀请。"
            />
          </div>
        ) : (
          <form
            id={dialogFormId}
            className="space-y-4"
            onSubmit={(event) => void handleSubmit(event)}
          >
            <Input
              label="用户名"
              required
              maxLength={64}
              autoComplete="off"
              placeholder="例如 ops-lin"
              description="最多 64 个字符，不可与现有成员重名。"
              value={name}
              onChange={(event) => setName(event.target.value)}
            />
            <Input
              label="邮箱"
              required
              type="email"
              maxLength={254}
              autoComplete="off"
              placeholder="name@example.com"
              value={email}
              onChange={(event) => setEmail(event.target.value)}
            />
            <RadioGroup
              label="分配角色"
              value={role}
              onValueChange={(value) => setRole(value as TeamRole)}
              options={ROLE_RADIO_OPTIONS}
            />
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}
