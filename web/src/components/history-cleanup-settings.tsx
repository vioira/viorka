import { Settings2 } from 'lucide-react';
import { useEffect, useId, useRef, useState } from 'react';
import type { Session } from '@/api/auth';
import {
  type CleanupPolicy,
  type CleanupPreview,
  type CleanupScope,
  type CleanupStatus,
  cleanupKinds,
  cleanupStates,
  getCleanup,
  previewCleanup,
  saveCleanup,
  validCleanupPolicy,
} from '@/api/history-cleanup';
import { Button } from '@/components/arc/button/button';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { Drawer, DrawerContent, DrawerTrigger } from '@/components/arc/drawer/drawer';
import { Input } from '@/components/arc/input/input';
import { Select } from '@/components/arc/select/select';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import InitialSkeleton from '@/components/initial-skeleton';
import { useRealtimeConnection } from '@/hooks/realtime';
import { formatLocalTimestamp } from '@/views/users/roles';

function ScopeOptions({
  title,
  options,
  values,
  onChange,
}: {
  title: string;
  options: { value: string; label: string }[];
  values: string[];
  onChange: (values: string[]) => void;
}) {
  return (
    <fieldset className="space-y-2">
      <legend>{title}</legend>
      <div className="grid gap-3 sm:grid-cols-2">
        {options.map((o) => (
          <Checkbox
            key={o.value}
            label={o.label}
            checked={values.includes(o.value)}
            onCheckedChange={(on) =>
              onChange(on ? [...values, o.value] : values.filter((v) => v !== o.value))
            }
          />
        ))}
      </div>
    </fieldset>
  );
}

const hours = Array.from({ length: 24 }, (_, h) => ({
  value: String(h),
  label: `${String(h).padStart(2, '0')}:00 UTC`,
}));

export default function HistoryCleanupSettings({
  scope,
  session,
}: {
  scope: CleanupScope;
  session: Session;
}) {
  const [open, setOpen] = useState(false);
  const [discard, setDiscard] = useState(false);
  const [status, setStatus] = useState<CleanupStatus | null>(null);
  const [draft, setDraft] = useState<CleanupPolicy | null>(null);
  const [preview, setPreview] = useState<CleanupPreview | null>(null);
  const [busy, setBusy] = useState<'load' | 'preview' | 'save' | null>(null);
  const [reload, setReload] = useState(0);
  const request = useRef<AbortController | null>(null);
  const { toast } = useToastStack();
  const { connected, initialized } = useRealtimeConnection();
  const offline = initialized && !connected;
  const formId = useId();
  const name = scope === 'tasks' ? '任务历史' : '审计日志';
  const dirty = !!draft && JSON.stringify(draft) !== JSON.stringify(status?.policy);
  const valid = !!draft && validCleanupPolicy(scope, draft);
  useEffect(() => {
    void reload;
    if (!open) return;
    const controller = new AbortController();
    request.current = controller;
    setBusy('load');
    getCleanup(scope, controller.signal)
      .then((v) => {
        if (controller.signal.aborted) return;
        setStatus(v);
        setDraft(v.policy);
      })
      .catch((e) => {
        if (!controller.signal.aborted)
          toast({
            id: `cleanup-${scope}-load`,
            type: 'error',
            title: e instanceof Error ? e.message : '读取清理策略失败，请重试。',
          });
      })
      .finally(() => {
        if (!controller.signal.aborted) setBusy(null);
      });
    return () => {
      request.current?.abort();
    };
  }, [open, scope, reload, toast]);
  function close() {
    request.current?.abort();
    setOpen(false);
    setDiscard(false);
    setStatus(null);
    setDraft(null);
    setPreview(null);
  }
  function change(next: Partial<CleanupPolicy>) {
    if (!draft) return;
    setDraft({ ...draft, ...next });
    setPreview(null);
  }
  async function submit(action: 'preview' | 'save') {
    if (!draft || !valid || offline || busy) return;
    const controller = new AbortController();
    request.current = controller;
    setBusy(action);
    setPreview(null);
    try {
      if (action === 'preview') {
        const v = await previewCleanup(scope, draft, session.csrf_token, controller.signal);
        if (!controller.signal.aborted) setPreview(v);
      } else {
        const v = await saveCleanup(scope, draft, session.csrf_token, controller.signal);
        if (!controller.signal.aborted) {
          setStatus(v);
          setDraft(v.policy);
          toast({ id: `cleanup-${scope}-saved`, type: 'success', title: `已保存${name}清理策略` });
        }
      }
    } catch (e) {
      if (!controller.signal.aborted)
        toast({
          id: `cleanup-${scope}-${action}`,
          type: 'error',
          title: e instanceof Error ? e.message : '请求失败，请重试。',
        });
    } finally {
      if (!controller.signal.aborted) setBusy(null);
    }
  }
  return (
    <Drawer
      open={open}
      onOpenChange={(next) => {
        if (next) {
          setBusy('load');
          setOpen(true);
        } else if (busy !== 'save') {
          if (dirty) setDiscard(true);
          else close();
        }
      }}
    >
      <DrawerTrigger asChild>
        <Button variant="secondary">
          <Settings2 size={16} aria-hidden="true" />
          清理设置
        </Button>
      </DrawerTrigger>
      <DrawerContent
        title={`${name}清理设置`}
        description="策略适用于整个实例，保存后从下次计划执行起生效。"
        footer={
          <div className="space-y-3">
            <div aria-live="polite" className="space-y-1 text-(length:--text-sm) tabular-nums">
              {preview && (
                <>
                  <p>
                    已超期 {preview.expired} 条，符合清理条件 {preview.eligible} 条。
                  </p>
                  <p className="text-(length:--text-xs) text-text-secondary">
                    截止时间（本地时间） {formatLocalTimestamp(preview.cutoff)}
                  </p>
                </>
              )}
            </div>
            <div className="flex flex-wrap justify-end gap-2">
              <Button
                variant="secondary"
                loading={busy === 'preview'}
                disabled={!valid || !!busy || offline}
                onClick={() => void submit('preview')}
              >
                预览影响
              </Button>
              <Button
                type="submit"
                form={formId}
                loading={busy === 'save'}
                disabled={!dirty || !valid || !!busy || offline}
              >
                保存策略
              </Button>
            </div>
          </div>
        }
      >
        {draft && status ? (
          <form
            id={formId}
            className="space-y-6"
            onSubmit={(event) => {
              event.preventDefault();
              void submit('save');
            }}
          >
            <fieldset disabled={!!busy || offline} className="min-w-0 space-y-5">
              <Checkbox
                label="启用自动清理"
                checked={draft.enabled}
                onCheckedChange={(v) => change({ enabled: v === true })}
              />
              <Input
                label="保留天数"
                type="number"
                min={1}
                max={36500}
                required
                value={Number.isFinite(draft.retention_days) ? draft.retention_days : ''}
                description={
                  scope === 'tasks'
                    ? '按已结束任务的最后更新时间计算。'
                    : '按审计日志产生时间计算。'
                }
                onChange={(e) => change({ retention_days: e.target.valueAsNumber })}
              />
              <div className="space-y-3">
                <Checkbox
                  label="启用数量保留限制"
                  checked={draft.keep_count !== 0}
                  onCheckedChange={(v) => change({ keep_count: v === true ? 512 : 0 })}
                />
                {draft.keep_count !== 0 && (
                  <Input
                    label="至少保留条数"
                    type="number"
                    min={1}
                    max={2147483647}
                    required
                    value={Number.isFinite(draft.keep_count) ? draft.keep_count : ''}
                    description="按所选范围合计，优先保留最近的记录。"
                    onChange={(e) =>
                      change({
                        keep_count:
                          e.target.valueAsNumber === 0 ? Number.NaN : e.target.valueAsNumber,
                      })
                    }
                  />
                )}
              </div>
              <ScopeOptions
                title={scope === 'tasks' ? '任务类型' : '日志来源'}
                options={cleanupKinds[scope]}
                values={draft.kinds}
                onChange={(kinds) => change({ kinds })}
              />
              {scope === 'tasks' && (
                <div className="space-y-2">
                  <ScopeOptions
                    title="任务终态"
                    options={cleanupStates}
                    values={draft.states ?? []}
                    onChange={(states) => change({ states })}
                  />
                  <p className="text-(length:--text-xs) text-text-secondary">
                    每个节点最近一次更新和待核对回执始终保留。
                  </p>
                </div>
              )}
              <div className="grid gap-4 sm:grid-cols-2">
                <Select
                  label="执行频率"
                  value={draft.frequency}
                  options={[
                    { value: 'hourly', label: '每小时整点（UTC）' },
                    { value: 'daily', label: '每天' },
                  ]}
                  onValueChange={(v) => change({ frequency: v === 'daily' ? 'daily' : 'hourly' })}
                />
                {draft.frequency === 'daily' && (
                  <Select
                    label="执行时间（UTC）"
                    value={String(draft.hour_utc)}
                    options={hours}
                    onValueChange={(v) => change({ hour_utc: Number(v) })}
                  />
                )}
              </div>
            </fieldset>
            <section className="space-y-2 border-t border-border pt-4">
              <h2 className="font-medium">执行记录</h2>
              <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 tabular-nums">
                <dt>下次执行</dt>
                <dd>{status.next_run ? formatLocalTimestamp(status.next_run) : '已关闭'}</dd>
                <dt>上次执行</dt>
                <dd>
                  {status.last_run
                    ? `${formatLocalTimestamp(status.last_run)}，${status.last_result === 'failed' ? '失败' : '成功'}，已清理 ${status.last_deleted} 条`
                    : '尚未执行'}
                </dd>
              </dl>
              <p className="text-(length:--text-xs) text-text-secondary">
                时间按本地时区显示。每次最多清理 512 条，删除后无法在列表中恢复。
              </p>
            </section>
          </form>
        ) : busy === 'load' ? (
          <InitialSkeleton label="正在读取清理策略" />
        ) : (
          <Button variant="secondary" onClick={() => setReload((n) => n + 1)} disabled={offline}>
            重新读取策略
          </Button>
        )}
        {offline && (
          <p role="status" className="text-text-secondary">
            管理连接已断开，连接恢复后可继续。
          </p>
        )}
        <Dialog open={discard} onOpenChange={setDiscard}>
          <DialogContent
            title="放弃清理策略更改？"
            description="关闭后将丢弃本次未保存的修改。"
            footer={
              <>
                <Button variant="secondary" onClick={() => setDiscard(false)}>
                  继续编辑
                </Button>
                <Button variant="danger" onClick={close}>
                  放弃更改
                </Button>
              </>
            }
          />
        </Dialog>
      </DrawerContent>
    </Drawer>
  );
}
