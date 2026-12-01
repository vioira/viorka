import { useId, useState } from 'react';
import type { Session } from '@/api/auth';
import { ApiError } from '@/api/client';
import { type Account, createMember, saveAllocation, type UserAllocation } from '@/api/users';
import { Button } from '@/components/arc/button/button';
import { Drawer, DrawerContent, DrawerTrigger } from '@/components/arc/drawer/drawer';
import { Input } from '@/components/arc/input/input';
import { PasswordField } from '@/components/arc/password-field/password-field';
import InitialSkeleton from '@/components/initial-skeleton';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import AllocationResources from './AllocationResources';
import QuotaFields, { quotaDraft, quotaPolicy } from './QuotaFields';
import { useAllocation } from './useAllocation';

interface Props {
  account?: Account;
  session: Session;
  onSaved: () => Promise<void>;
}

export default function MemberAllocationDrawer(props: Props) {
  const [open, setOpen] = useState(false);
  const [saving, setSaving] = useState(false);
  return (
    <Drawer
      open={open}
      onOpenChange={(value) => {
        if (!saving) setOpen(value);
      }}
    >
      <DrawerTrigger asChild>
        <Button variant={props.account ? 'secondary' : 'primary'}>
          {props.account ? '管理分配' : '创建普通用户'}
        </Button>
      </DrawerTrigger>
      {open && (
        <AllocationDrawerContent
          {...props}
          saving={saving}
          setSaving={setSaving}
          onClose={() => setOpen(false)}
        />
      )}
    </Drawer>
  );
}

function AllocationDrawerContent({
  account,
  session,
  saving,
  setSaving,
  onSaved,
  onClose,
}: Props & { saving: boolean; setSaving: (value: boolean) => void; onClose: () => void }) {
  const { data, loading, refresh } = useAllocation(account?.id ?? null);
  const formId = useId();
  const [conflictVersion, setConflictVersion] = useState<number>();
  const canEdit = !account || Boolean(data);
  return (
    <DrawerContent
      title={account ? `管理 ${account.username} 的分配` : '创建普通用户'}
      description="中转与订阅分别计量。每月按 UTC 重置，短月取最后一天。到期日留空表示长期有效。"
      footer={
        <>
          <Button type="button" variant="secondary" disabled={saving} onClick={onClose}>
            取消
          </Button>
          {((data && conflictVersion === data.version) || (!canEdit && !loading)) && (
            <Button
              type="button"
              variant="secondary"
              disabled={loading || saving}
              onClick={refresh}
            >
              重新读取分配
            </Button>
          )}
          {canEdit && (
            <Button type="submit" form={formId} disabled={!canEdit || loading} loading={saving}>
              {account ? '保存分配' : '创建用户'}
            </Button>
          )}
        </>
      }
    >
      {!canEdit && loading && <InitialSkeleton label="正在读取用户分配" lines={6} />}
      {canEdit && (
        <AllocationForm
          key={data?.version ?? 'new'}
          formId={formId}
          account={account}
          session={session}
          initial={data}
          saving={saving || loading}
          setSaving={setSaving}
          onConflict={() => setConflictVersion(data?.version)}
          onSaved={async () => {
            onClose();
            await onSaved();
          }}
        />
      )}
    </DrawerContent>
  );
}

function AllocationForm({
  account,
  session,
  initial,
  formId,
  saving,
  setSaving,
  onSaved,
  onConflict,
}: Props & {
  initial?: UserAllocation;
  formId: string;
  saving: boolean;
  setSaving: (v: boolean) => void;
  onConflict: () => void;
}) {
  const [username, setUsername] = useState('');
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [relayQuota, setRelayQuota] = useState(() => quotaDraft(initial?.relay_quota));
  const [subQuota, setSubQuota] = useState(() => quotaDraft(initial?.subscription_quota));
  const [relays, setRelays] = useState(initial?.relay_route_ids ?? []);
  const [subs, setSubs] = useState(initial?.subscriptions.map((v) => v.id) ?? []);
  const [, reportError] = useToastFeedback('error');
  async function submit() {
    if (saving) return;
    setSaving(true);
    reportError('');
    try {
      const edit = {
        relay_quota: quotaPolicy(relayQuota),
        subscription_quota: quotaPolicy(subQuota),
        relay_route_ids: relays,
        subscription_ids: subs,
      };
      if (account && initial)
        await saveAllocation(session, account.id, { ...edit, version: initial.version });
      else {
        const length = new TextEncoder().encode(password).length;
        if (length < 12 || length > 72) throw new Error('密码需为 12 到 72 字节，请调整后重试。');
        await createMember(session, {
          ...edit,
          username: username.trim(),
          email: email.trim(),
          password,
        });
      }
      setPassword('');
      await onSaved();
    } catch (err) {
      if (account && err instanceof ApiError && err.status === 409) onConflict();
      reportError(err instanceof Error ? err.message : '未能保存用户分配，请重试。');
    } finally {
      setSaving(false);
    }
  }
  return (
    <form
      id={formId}
      onSubmit={(e) => {
        e.preventDefault();
        void submit();
      }}
    >
      <fieldset disabled={saving} className="min-w-0 space-y-8">
        {!account && (
          <div className="space-y-4">
            <Input
              label="用户名"
              autoComplete="off"
              required
              maxLength={64}
              value={username}
              onChange={(e) => setUsername(e.target.value)}
            />
            <Input
              label="邮箱（可选）"
              type="email"
              autoComplete="off"
              maxLength={254}
              value={email}
              onChange={(e) => setEmail(e.target.value)}
            />
            <PasswordField
              label="初始密码"
              autoComplete="new-password"
              required
              value={password}
              description="12 到 72 字节。"
              messages={{ showPassword: '显示密码', hidePassword: '隐藏密码' }}
              onChange={(e) => setPassword(e.target.value)}
            />
          </div>
        )}
        <QuotaFields
          label="中转额度"
          draft={relayQuota}
          initial={initial?.relay_quota}
          onChange={setRelayQuota}
        />
        <AllocationResources
          kind="relay"
          selected={relays}
          initial={initial?.relay_routes ?? []}
          onChange={setRelays}
        />
        <QuotaFields
          label="订阅额度"
          draft={subQuota}
          initial={initial?.subscription_quota}
          onChange={setSubQuota}
        />
        <AllocationResources
          kind="subscription"
          selected={subs}
          initial={initial?.subscriptions ?? []}
          onChange={setSubs}
        />
      </fieldset>
    </form>
  );
}
