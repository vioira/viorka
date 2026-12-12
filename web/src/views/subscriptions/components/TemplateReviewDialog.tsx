import { diffLines } from 'diff';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { Session } from '@/api/auth';
import {
  compareTemplate,
  listTemplateImpact,
  type TemplateComparison,
} from '@/api/subscription-template-history';
import type { SubscriptionTemplate, SubscriptionTemplateEdit } from '@/api/subscriptions';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import ScrollListEnd from '@/components/scroll-list-end';
import ScrollPicker from '@/components/scroll-picker';
import { optionId, useScrollList } from '@/hooks/use-scroll-list';
import { useDialogFocus } from './useDialogFocus';

export function templateParams(query: string): Record<string, string> {
  const params: Record<string, string> = Object.create(null);
  for (const [key, value] of new URLSearchParams(query)) {
    if (Object.hasOwn(params, key)) throw new Error('预览参数不能重复。');
    params[key] = value;
  }
  return params;
}

export function Comparison({ value }: { value: TemplateComparison }) {
  const { services, changed, start_line, before, after, truncated, before_invalid, after_invalid } =
    value;
  const changes = useMemo(
    () =>
      changed && !before_invalid && !after_invalid
        ? diffLines(before, after, { maxEditLength: 512 })
        : undefined,
    [changed, before, after, before_invalid, after_invalid],
  );
  return (
    <section className="min-w-0 space-y-3" aria-label="脱敏输出差异">
      <p role="status" className="text-sm">
        {services} 个可导出服务。
        {before_invalid || after_invalid
          ? '请检查模板的输出。'
          : changed
            ? `首处变化位于第 ${start_line} 行。`
            : '两份脱敏输出相同。'}
        {truncated && '差异较长，仅显示前段。'}
      </p>
      {changes ? (
        <>
          <p className="text-(length:--text-xs) text-text-secondary">
            − 当前版本删除的行，+ 待保存版本新增的行
          </p>
          <pre className="max-h-80 overflow-auto whitespace-pre-wrap break-all rounded-(--radius-control) border border-border-subtle text-(length:--text-xs)">
            {changes.map((change, index) => {
              const prefix = change.added ? '+' : change.removed ? '−' : ' ';
              const lines = change.value.replace(/\n$/, '').split('\n');
              return (
                <span
                  // biome-ignore lint/suspicious/noArrayIndexKey: Diff chunks are a read-only snapshot.
                  key={index}
                  className={`block px-3 ${change.added ? 'bg-(--success-muted)' : change.removed ? 'bg-(--danger-muted)' : ''}`}
                >
                  {lines.map((line) => `${prefix} ${line}`).join('\n')}
                  {!truncated && !change.value.endsWith('\n') && ' （无末尾换行）'}
                </span>
              );
            })}
          </pre>
        </>
      ) : (
        (changed || before_invalid || after_invalid) && (
          <div className="grid min-w-0 gap-4 md:grid-cols-2">
            {!before_invalid && !after_invalid && (
              <p className="text-(length:--text-xs) text-text-secondary md:col-span-2">
                变更行较多，以下并排显示两个版本的差异片段。
              </p>
            )}
            {[
              { name: '当前版本', text: before, invalid: before_invalid },
              { name: '待保存版本', text: after, invalid: after_invalid },
            ].map((side) => (
              <div key={side.name} className="min-w-0 space-y-2">
                <h3 className="text-sm font-medium">{side.name}</h3>
                <pre className="max-h-56 overflow-auto whitespace-pre-wrap break-all rounded-(--radius-control) border border-(--border-subtle) p-3 text-xs">
                  {side.invalid ? '无法生成配置' : side.text || '此处无内容'}
                </pre>
              </div>
            ))}
          </div>
        )
      )}
    </section>
  );
}

export default function TemplateReviewDialog({
  source,
  draft,
  session,
  userAgent = '',
  query = '',
  busy,
  restoreVersion,
  onClose,
  onConfirm,
}: {
  source: SubscriptionTemplate;
  draft: SubscriptionTemplateEdit;
  session: Session;
  userAgent?: string;
  query?: string;
  busy: boolean;
  restoreVersion?: number;
  onClose: () => void;
  onConfirm: () => void;
}) {
  const { toast } = useToastStack();
  const focus = useDialogFocus();
  const fetchPage = useCallback(
    (index: number, signal: AbortSignal, size: number) =>
      listTemplateImpact(source.id, index, signal, size),
    [source.id],
  );
  const list = useScrollList({ fetchPage, keyOf: optionId, errorTitle: '未能读取关联订阅' });
  const { items, loading } = list;
  const [choice, setChoice] = useState('');
  const selected = choice || items?.[0]?.id || '';
  const [checking, setChecking] = useState(false);
  const [comparison, setComparison] = useState<TemplateComparison | null>(null);
  const compareAbort = useRef<AbortController | null>(null);
  useEffect(() => {
    return () => compareAbort.current?.abort();
  }, []);
  async function compare() {
    if (!selected || checking) return;
    const controller = new AbortController();
    compareAbort.current = controller;
    setChecking(true);
    try {
      const result = await compareTemplate(
        source.id,
        selected,
        draft,
        userAgent,
        templateParams(query),
        session,
        controller.signal,
      );
      if (!controller.signal.aborted) setComparison(result);
    } catch (error) {
      if (!controller.signal.aborted)
        toast({
          id: 'template-compare',
          type: 'error',
          title: '未能比较订阅输出',
          description: error instanceof Error ? error.message : '请检查订阅与模板。',
        });
    } finally {
      if (!controller.signal.aborted) setChecking(false);
    }
  }
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !busy) onClose();
      }}
    >
      <DialogContent
        {...focus}
        data-subscription-management
        className="[--dialog-width:760px]"
        title={restoreVersion ? `回退到版本 ${restoreVersion}？` : '保存共享配置模板？'}
        description={`“${source.name}”被 ${source.references} 条规则引用。保存后，命中这些规则的客户端将在下次拉取时使用新配置。`}
        footer={
          <>
            <Button variant="secondary" disabled={busy} onClick={onClose}>
              返回
            </Button>
            <Button loading={busy} disabled={items === null} onClick={onConfirm}>
              {restoreVersion ? '确认回退模板' : '确认保存模板'}
            </Button>
          </>
        }
      >
        <div className="min-w-0 space-y-4">
          {list.total !== undefined && list.total > 0 && (
            <p className="text-(length:--text-sm) text-text-secondary tabular-nums">
              共影响 {list.total} 个订阅
            </p>
          )}
          {items === null ? (
            <div className="flex items-center gap-3">
              <span className="text-sm text-(--text-secondary)">
                {loading ? '正在读取关联订阅' : '关联订阅尚未读取'}
              </span>
              {list.failed && <ScrollListEnd list={list} />}
            </div>
          ) : items.length === 0 ? (
            <p className="text-sm">当前没有订阅选用此模板的已启用规则。</p>
          ) : (
            <>
              <ScrollPicker
                label="受影响的订阅"
                searchLabel="搜索订阅名称或用户"
                placeholder="选择受影响的订阅"
                list={list}
                value={selected}
                options={items.map((item) => ({
                  value: item.id,
                  label: `${item.name}（${item.owner_name}）`,
                }))}
                onValueChange={(id) => {
                  if (id === selected) return;
                  compareAbort.current?.abort();
                  setChecking(false);
                  setComparison(null);
                  setChoice(id);
                }}
              />
              <p className="text-xs text-(--text-secondary)">
                比较保留所选订阅的服务名称、顺序和本机端口，公网地址与凭证使用示例值。
              </p>
              <div className="flex flex-wrap gap-3">
                <Button
                  variant="secondary"
                  loading={checking}
                  disabled={busy}
                  onClick={() => void compare()}
                >
                  比较脱敏输出
                </Button>
              </div>
            </>
          )}
          {comparison && <Comparison value={comparison} />}
        </div>
      </DialogContent>
    </Dialog>
  );
}
