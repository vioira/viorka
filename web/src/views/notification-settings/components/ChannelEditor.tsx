import { useRef, useState } from 'react';
import { type AlertChannel, type AlertDeliveryQueue, channelLabels } from '@/api/alerts';
import { Button } from '@/components/arc/button/button';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { Input } from '@/components/arc/input/input';
import { PasswordField } from '@/components/arc/password-field/password-field';
import { Select } from '@/components/arc/select/select';
import ChannelQueue from './ChannelQueue';

export default function ChannelEditor({
  initial,
  hasSecret,
  queue,
  pending,
  cancel,
  save,
}: {
  initial: AlertChannel;
  hasSecret: boolean;
  queue?: AlertDeliveryQueue;
  pending: boolean;
  cancel: () => void;
  save: (v: AlertChannel, secret: string, count: number) => Promise<number | undefined>;
}) {
  const [v, set] = useState(initial);
  const [secret, setSecret] = useState('');
  const [hookURL, setHookURL] = useState('');
  const [confirmCount, setConfirmCount] = useState<number | null>(null);
  const submitButton = useRef<HTMLButtonElement>(null);
  const smtp = v.kind === 'smtp';
  const webhook = v.kind === 'webhook';
  const tg = v.kind === 'telegram';
  const needsSecret =
    !hasSecret ||
    v.kind !== initial.kind ||
    (!tg &&
      (v.target !== initial.target ||
        v.smtp_server !== initial.smtp_server ||
        v.smtp_user !== initial.smtp_user ||
        v.smtp_from !== initial.smtp_from));
  const targetChanged =
    v.kind !== initial.kind ||
    v.target !== initial.target ||
    v.proxy !== initial.proxy ||
    v.topic_id !== initial.topic_id ||
    (smtp && needsSecret) ||
    (!v.target && Boolean(secret));
  async function submit(count: number) {
    const credential = webhook && secret ? JSON.stringify({ url: hookURL, key: secret }) : secret;
    // Only a save can compare a write-only Bark key. An unchanged key commits
    // with zero cancellations. A changed key requires review before committing.
    const review = await save(v, credential, count);
    setConfirmCount(review ?? null);
  }
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        if (targetChanged && queue?.pending) setConfirmCount(queue.pending);
        else void submit(0);
      }}
    >
      <fieldset disabled={pending} className="space-y-4">
        <Input
          label="渠道名称"
          required
          maxLength={100}
          value={v.name}
          onChange={(e) => set({ ...v, name: e.target.value })}
        />
        <Select
          label="渠道类型"
          options={Object.entries(channelLabels).map(([value, label]) => ({ value, label }))}
          value={v.kind}
          onValueChange={(k) => {
            set({
              id: v.id,
              name: v.name,
              system_events: v.system_events,
              kind: k as AlertChannel['kind'],
              proxy: undefined,
              topic_id: undefined,
              target: k === 'bark' ? 'https://api.day.app' : '',
            });
            setSecret('');
            setHookURL('');
          }}
        />
        {smtp && (
          <>
            <Input
              label="SMTP 服务器与端口"
              required
              placeholder="smtp.example.com:465"
              value={v.smtp_server ?? ''}
              onChange={(e) => set({ ...v, smtp_server: e.target.value })}
              description="465 使用 TLS，其他端口要求 STARTTLS。"
            />
            <Input
              label="SMTP 用户名"
              required
              value={v.smtp_user ?? ''}
              onChange={(e) => set({ ...v, smtp_user: e.target.value })}
            />
            <Input
              label="发件人邮箱"
              type="email"
              required
              value={v.smtp_from ?? ''}
              onChange={(e) => set({ ...v, smtp_from: e.target.value })}
            />
          </>
        )}
        {(tg || smtp || v.kind === 'bark') && (
          <Input
            label={tg ? 'Chat ID' : smtp ? '收件人邮箱' : 'Bark 服务地址'}
            type={tg ? 'text' : smtp ? 'email' : 'url'}
            required
            description={
              tg
                ? '填写会话 ID 或频道用户名。'
                : smtp
                  ? undefined
                  : '填写官方或自建服务的 HTTPS 地址。'
            }
            value={v.target}
            onChange={(e) => set({ ...v, target: e.target.value })}
          />
        )}
        {webhook && (
          <PasswordField
            label="HTTPS Webhook 地址"
            required={needsSecret || !!secret}
            value={hookURL}
            onChange={(e) => setHookURL(e.target.value)}
            autoComplete="new-password"
            description="地址与签名密钥一起加密保存，修改时请同时填写。"
          />
        )}
        {tg && (
          <>
            <Input
              label="Topic ID"
              type="number"
              min={1}
              max={2147483647}
              step={1}
              description="发送到群组话题时填写。"
              value={v.topic_id ?? ''}
              onChange={(e) =>
                set({ ...v, topic_id: e.target.value ? Number(e.target.value) : undefined })
              }
            />
            <Input
              label="HTTPS 正向代理"
              type="url"
              placeholder="https://proxy.example.com:443"
              description="留空使用默认网络。代理必须解析到公网地址。"
              value={v.proxy ?? ''}
              onChange={(e) => set({ ...v, proxy: e.target.value || undefined })}
            />
          </>
        )}
        <PasswordField
          label={
            tg
              ? 'Bot Token'
              : smtp
                ? 'SMTP 密码或授权码'
                : v.kind === 'bark'
                  ? '设备 Key'
                  : webhook
                    ? 'HMAC-SHA256 签名密钥'
                    : '机器人 Webhook 地址'
          }
          messages={{ showPassword: '显示凭证', hidePassword: '隐藏凭证' }}
          autoComplete="new-password"
          required={needsSecret || (webhook && !!hookURL)}
          minLength={webhook ? 16 : undefined}
          description={needsSecret ? undefined : '已保存凭证，留空继续使用。'}
          value={secret}
          onChange={(e) => setSecret(e.target.value)}
        />
        <Checkbox
          label="接收配额、续费、引擎及控制台安全事件"
          checked={!!v.system_events}
          onCheckedChange={(value) => set({ ...v, system_events: value === true })}
        />
        {queue && (
          <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 border-y border-border py-3 tabular-nums">
            <ChannelQueue queue={queue} />
          </dl>
        )}
        {hasSecret && v.kind === 'bark' && initial.kind === 'bark' && (
          <p className="text-text-secondary">
            更换服务地址或设备 Key 会取消待发和重试通知。地址不变时，留空或重填原 Key 可保留队列。
          </p>
        )}
        <div className="flex flex-wrap gap-2">
          <Button ref={submitButton} type="submit" loading={pending}>
            保存渠道
          </Button>
          <Button type="button" variant="secondary" onClick={cancel}>
            取消
          </Button>
        </div>
      </fieldset>
      <Dialog
        open={confirmCount !== null}
        onOpenChange={(open) => {
          if (!open && !pending) setConfirmCount(null);
        }}
      >
        <DialogContent
          title="更换投递目标"
          description={`保存后将取消“${initial.name}”的 ${confirmCount ?? 0} 条待发通知，已发出的请求无法撤回。`}
          onCloseAutoFocus={(event) => {
            if (submitButton.current?.isConnected) {
              event.preventDefault();
              submitButton.current.focus();
            }
          }}
          footer={
            <>
              <Button
                type="button"
                variant="secondary"
                disabled={pending}
                onClick={() => setConfirmCount(null)}
              >
                返回编辑
              </Button>
              <Button
                type="button"
                variant="danger"
                loading={pending}
                onClick={() => {
                  if (confirmCount !== null) void submit(confirmCount);
                }}
              >
                保存并取消通知
              </Button>
            </>
          }
        />
      </Dialog>
    </form>
  );
}
