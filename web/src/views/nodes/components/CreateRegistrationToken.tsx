import { KeyRound, Plus, RefreshCw } from 'lucide-react';
import { useCallback, useEffect, useId, useRef, useState } from 'react';
import type { Session } from '@/api/auth';
import { ApiError } from '@/api/client';
import type { Catalog, Category } from '@/api/public-status';
import {
  createRegistrationToken,
  getRegistrationTokenValue,
  type RegistrationSecret,
  type RegistrationToken,
} from '@/api/registration';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogClose, DialogContent, DialogTrigger } from '@/components/arc/dialog/dialog';
import { Input } from '@/components/arc/input/input';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import type { useCategoryCatalog } from '@/components/node-classification/use-category-catalog';
import {
  EnrollmentCategories,
  enrollmentCategories,
} from '@/components/registration/EnrollmentCategories';
import { InstallInstructions } from '@/components/registration/InstallInstructions';
import { useToastFeedback } from '@/hooks/use-toast-feedback';

const inputClass =
  'min-w-0 border-text-muted! placeholder:text-text-secondary! focus:border-(--accent-strong)!';

export function RegistrationCategorySummary({
  ids,
  catalog,
}: {
  ids?: string[];
  catalog: Catalog | null;
}) {
  if (!ids?.length) return null;
  const selected = new Set(ids);
  const items = catalog?.items.filter((item) => selected.has(item.id));
  if (!items || items.length !== ids.length) {
    return <p className="text-text-secondary">分组与标签待刷新</p>;
  }
  const group = items.find((item) => item.kind === 'group');
  const tags = items
    .filter((item) => item.kind === 'tag')
    .map((item) => item.name)
    .join('、');
  return (
    <div className="flex min-w-0 flex-wrap gap-x-5 gap-y-1 text-text-secondary">
      {group && (
        <span className="min-w-0 truncate" title={group.name}>
          分组 <span className="text-foreground">{group.name}</span>
        </span>
      )}
      {tags && (
        <span className="min-w-0 truncate" title={tags}>
          标签 <span className="text-foreground">{tags}</span>
        </span>
      )}
    </div>
  );
}

export default function CreateRegistrationToken({
  session,
  catalogState,
  onCreated,
  existing,
  disabled,
}: {
  session: Session;
  catalogState: ReturnType<typeof useCategoryCatalog>;
  onCreated?: (hasCategories: boolean) => void;
  existing?: RegistrationToken;
  disabled?: boolean;
}) {
  const dialogFormId = useId();
  const [open, setOpen] = useState(false);
  const [name, setName] = useState('');
  const [prefix, setPrefix] = useState('');
  const [kind, setKind] = useState<RegistrationToken['kind']>('vps');
  const [selected, setSelected] = useState<Category[]>([]);
  const [hours, setHours] = useState('24');
  const [maxUses, setMaxUses] = useState('50');
  const [result, setResult] = useState<RegistrationSecret | null>(null);
  const [attempt, setAttempt] = useState(0);
  const [pending, setPending] = useState(false);
  const busy = useRef(false);
  const [, error] = useToastFeedback('error');
  const [, success] = useToastFeedback('success');
  const close = useCallback(() => {
    setOpen(false);
    setResult(null);
    setName('');
    setPrefix('');
    setKind('vps');
    setSelected([]);
    setHours('24');
    setMaxUses('50');
  }, []);
  useEffect(() => {
    if (!open || !existing) return;
    void attempt;
    const controller = new AbortController();
    setPending(true);
    getRegistrationTokenValue(existing.id, controller.signal)
      .then((token) => {
        if (!controller.signal.aborted) setResult({ ...existing, token });
      })
      .catch((cause) => {
        if (!controller.signal.aborted)
          error(cause instanceof Error ? cause.message : '无法读取令牌，请重试。');
      })
      .finally(() => {
        if (!controller.signal.aborted) setPending(false);
      });
    return () => controller.abort();
  }, [open, existing, attempt, error]);
  useEffect(() => {
    if (!result) return;
    const timer = setInterval(() => {
      if (Date.parse(result.expires_at) <= Date.now()) close();
    }, 1000);
    return () => clearInterval(timer);
  }, [result, close]);
  return (
    <Dialog
      open={open}
      onOpenChange={(value) => {
        if (busy.current) return;
        if (value) setOpen(true);
        else close();
      }}
    >
      <DialogTrigger asChild>
        <Button
          size={existing ? 'sm' : 'md'}
          variant={existing ? 'secondary' : 'primary'}
          disabled={disabled}
          aria-label={existing ? `查看 ${existing.name} 的安装命令` : undefined}
        >
          {existing ? (
            <KeyRound size={15} aria-hidden="true" />
          ) : (
            <Plus size={16} aria-hidden="true" />
          )}
          {existing ? '查看命令' : '创建令牌'}
        </Button>
      </DialogTrigger>
      <DialogContent
        title={result || existing ? '批量注册令牌' : '创建批量注册令牌'}
        description={
          result || existing ? (result?.name ?? existing?.name) : '新节点会自动应用所选分组和标签。'
        }
        className="[--dialog-width:720px]"
        footer={
          result || existing ? (
            <DialogClose asChild>
              <Button variant="secondary">关闭</Button>
            </DialogClose>
          ) : (
            <>
              <DialogClose asChild>
                <Button variant="secondary" disabled={pending} type="button">
                  取消
                </Button>
              </DialogClose>
              <Button
                type="submit"
                loading={pending}
                disabled={pending || disabled}
                form={dialogFormId}
              >
                <Plus size={16} aria-hidden="true" />
                创建令牌
              </Button>
            </>
          )
        }
        onPointerDownOutside={(event) => {
          if (result) event.preventDefault();
        }}
        onEscapeKeyDown={(event) => {
          const form = document.getElementById(dialogFormId);
          if (form?.querySelector('[aria-haspopup][aria-expanded="true"]')) event.preventDefault();
        }}
      >
        {result ? (
          <div className="min-w-0 space-y-5">
            <RegistrationCategorySummary ids={result.category_ids} catalog={catalogState.catalog} />
            <InstallInstructions registration enrollment={result} />
            <p className="text-(length:--text-xs) text-text-secondary">
              {result.used_count === result.max_uses
                ? '名额已用尽，仅可重试同一身份的注册。'
                : '有效期内可在令牌列表再次查看，撤销后不可使用。'}
            </p>
          </div>
        ) : existing ? (
          <div aria-busy={pending} className="space-y-4">
            <p className="text-text-secondary">{pending ? '正在读取令牌…' : '令牌尚未读取'}</p>
            <Button
              variant="secondary"
              disabled={pending}
              onClick={() => setAttempt((value) => value + 1)}
            >
              <RefreshCw size={16} aria-hidden="true" />
              重新读取
            </Button>
          </div>
        ) : (
          <form
            id={dialogFormId}
            onSubmit={async (event) => {
              event.preventDefault();
              if (busy.current) return;
              if (disabled || !navigator.onLine) {
                error('连接已中断，请在恢复连接后重新创建令牌。');
                return;
              }
              if (
                !name.trim() ||
                new TextEncoder().encode(name.trim()).length > 128 ||
                new TextEncoder().encode(prefix).length > 32
              ) {
                error('令牌名称须为 1 到 128 字节，节点名称前缀最多 32 字节。');
                return;
              }
              busy.current = true;
              setPending(true);
              try {
                const categories = enrollmentCategories(selected, catalogState.catalog);
                const created = await createRegistrationToken(session, {
                  name: name.trim(),
                  kind,
                  name_prefix: prefix,
                  expires_in_hours: Number(hours),
                  max_uses: Number(maxUses),
                  categories,
                });
                setResult(created);
                success('批量注册令牌已创建。');
                onCreated?.(!!categories);
              } catch (cause) {
                if (cause instanceof ApiError && cause.code === 'category_conflict') {
                  void catalogState.refresh();
                }
                const message = cause instanceof Error ? cause.message : '无法创建批量注册令牌。';
                error(
                  cause instanceof ApiError && cause.kind !== 'http'
                    ? `${message} 创建结果可能未知，请先刷新令牌列表，避免重复提交。`
                    : message,
                );
              } finally {
                busy.current = false;
                setPending(false);
              }
            }}
          >
            <fieldset
              disabled={pending}
              className="min-w-0 space-y-3 sm:space-y-4 [&_label]:text-text-secondary! [&_[id$=-description]]:text-text-secondary!"
            >
              <div className="grid min-w-0 items-start gap-3 sm:grid-cols-2 sm:gap-4">
                <Input
                  label="令牌名称"
                  className={inputClass}
                  value={name}
                  onChange={(event) => setName(event.target.value)}
                  required
                  maxLength={128}
                  placeholder="例如香港节点部署"
                />
                <div className="flex flex-wrap items-center justify-between gap-2 sm:grid sm:justify-items-start">
                  <span className="font-medium text-text-secondary">节点类型</span>
                  <SegmentedControl
                    label="节点类型"
                    value={kind}
                    onValueChange={(value) => setKind(value as RegistrationToken['kind'])}
                    options={[
                      { value: 'vps', label: '公网 VPS' },
                      { value: 'nat', label: 'NAT VPS' },
                    ]}
                  />
                </div>
              </div>
              <Input
                label="节点名称前缀（可选）"
                className={inputClass}
                placeholder="例如 hk-"
                description="未指定节点名称时，使用前缀加服务器主机名。"
                value={prefix}
                onChange={(event) => setPrefix(event.target.value)}
                maxLength={32}
              />
              <EnrollmentCategories
                catalogState={catalogState}
                selected={selected}
                onChange={setSelected}
              />
              <div className="grid min-w-0 grid-cols-2 gap-3 sm:gap-4">
                <Input
                  label="有效期（小时）"
                  className={inputClass}
                  type="number"
                  min={1}
                  max={720}
                  step={1}
                  required
                  value={hours}
                  onChange={(event) => setHours(event.target.value)}
                />
                <Input
                  label="最多注册节点数"
                  className={inputClass}
                  type="number"
                  min={1}
                  max={10000}
                  step={1}
                  required
                  value={maxUses}
                  onChange={(event) => setMaxUses(event.target.value)}
                />
              </div>
            </fieldset>
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}
