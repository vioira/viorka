import { ArrowRight, ChevronDown, Send } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import type { Session } from '@/api/auth';
import { canOperateEngine, type EngineRecord, type EngineService } from '@/api/engines';
import { Badge, type BadgeTone } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { RadioGroup } from '@/components/arc/radio-group/radio-group';
import { Tooltip } from '@/components/arc/tooltip/tooltip';
import EmptyStates from '@/components/empty-states';
import EngineOperation from './EngineOperation';
import { engineBudget } from './engine-budget';
import { type DraftChange, engineDraftChanges } from './engine-draft-diff';
import { RelayImpactReview, useRelayReview } from './RelayImpactReview';
import { ServiceGrantLinks, serviceRemovalBlock } from './ServiceRemoval';

export interface DisplayReviewField {
  label: string;
  value: string;
  before?: string;
  mono?: boolean;
  fullValue?: string;
}

const monoFieldLabels = new Set([
  '协议配置',
  '证书标识',
  '监听地址',
  '监听端口',
  '监听入口',
  '覆盖端口',
  '覆盖握手目标',
  '覆盖服务器名称',
  '目标地址',
  '目标端口',
  '服务器名称',
  '公网地址',
  '公网端口',
  '公网入口',
  '域名',
  '域名后缀',
  'IP 网段',
  'GeoIP',
  'GeoSite',
  '端口',
  '端口范围',
]);

function formatHostPort(host: string, port: string): string {
  const formattedHost = host.includes(':') && !host.startsWith('[') ? `[${host}]` : host;
  return `${formattedHost}:${port}`;
}

function compactHash(value: string): { display: string; fullValue?: string } {
  if (/^[0-9a-f]{24,}$/i.test(value)) {
    return { display: `${value.slice(0, 8)}…${value.slice(-6)}`, fullValue: value };
  }
  return { display: value };
}

export function formatReviewFields(change: DraftChange): DisplayReviewField[] {
  const visible = change.fields.filter(
    (field) =>
      change.kind === '修改' ||
      (field.label !== '名称' &&
        (change.kind === '新增' ? field.after : field.before) !== '未设置'),
  );
  if (change.kind === '修改') {
    return visible.map((field) => {
      const next = compactHash(field.after);
      const prev = compactHash(field.before);
      return {
        label: field.label,
        before: prev.display,
        value: next.display,
        mono: monoFieldLabels.has(field.label),
        fullValue: next.fullValue,
      };
    });
  }

  const fieldValue = (field: DraftChange['fields'][number]) =>
    change.kind === '新增' ? field.after : field.before;
  const byLabel = new Map(visible.map((field) => [field.label, fieldValue(field)]));
  const endpointPairs: [string, string, string][] = [
    ['监听地址', '监听端口', '监听入口'],
    ['目标地址', '目标端口', '目标地址'],
    ['公网地址', '公网端口', '公网入口'],
  ];
  const consumed = new Set<string>();
  const rows: DisplayReviewField[] = [];

  for (const field of visible) {
    if (consumed.has(field.label)) continue;
    const pair = endpointPairs.find(([hostLabel]) => hostLabel === field.label);
    if (pair) {
      const [hostLabel, portLabel, combinedLabel] = pair;
      const host = byLabel.get(hostLabel);
      const port = byLabel.get(portLabel);
      if (host && port) {
        consumed.add(hostLabel);
        consumed.add(portLabel);
        rows.push({
          label: combinedLabel,
          value: formatHostPort(host, port),
          mono: true,
        });
        continue;
      }
    }
    const formatted = compactHash(fieldValue(field));
    rows.push({
      label: field.label,
      value: formatted.display,
      mono: monoFieldLabels.has(field.label),
      fullValue: formatted.fullValue,
    });
  }
  return rows;
}

function changeTone(kind: DraftChange['kind']): BadgeTone {
  if (kind === '新增') return 'success';
  if (kind === '删除') return 'danger';
  return 'warning';
}

export interface ReviewDiffDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  engine: EngineRecord;
  services: EngineService[];
  singleEngine?: boolean;

  session: Session;
  online: boolean;
  canEdit: boolean;
  saving: boolean;
  onDone: () => Promise<void>;
  onApplyAction: (
    key: string,
    allowUnreachable: boolean,
    snapshot: string,
  ) => Promise<{ id?: string; local_only?: boolean }>;
}

export default function ReviewDiffDialog({
  open,
  onOpenChange,
  engine,
  services,
  singleEngine,
  session,
  online,
  canEdit,
  saving,
  onDone,
  onApplyAction,
}: ReviewDiffDialogProps) {
  const [submitting, setSubmitting] = useState(false);
  const returnFocus = useRef<HTMLElement | null>(null);
  const [targetCheck, setTargetCheck] = useState('required');
  const [expandedOverrides, setExpandedOverrides] = useState<Record<string, boolean>>({});
  useEffect(() => {
    if (!open) {
      setTargetCheck('required');
      setExpandedOverrides({});
    }
  }, [open]);
  const changes = engineDraftChanges(
    engine.id,
    { ...engine.draft, services },
    engine.published_draft,
  );
  const addedCount = changes.filter((change) => change.kind === '新增').length;
  const modifiedCount = changes.filter((change) => change.kind === '修改').length;
  const deletionCount = changes.filter((change) => change.kind === '删除').length;
  const removesService =
    engine.name !== 'realm' &&
    changes.some((change) => change.kind === '删除' && change.resource === 'service');
  const deletionWarning = deletionCount
    ? `本次将删除 ${deletionCount} 项配置。${removesService ? '删除服务将中断相关连接，订阅中的对应入口也将失效。' : '删除的规则将不再处理流量。'}`
    : '';
  const blocked = services.flatMap((service) => {
    if (!open || (service.enabled && !service.pending_delete)) return [];
    const reason = serviceRemovalBlock(engine, service.id);
    return reason ? [{ service, reason }] : [];
  });
  const blockReason = [...new Set(blocked.map(({ reason }) => reason))].join('');
  const defaultExpanded = changes.length <= 3;
  const isExpanded = (id: string) => expandedOverrides[id] ?? defaultExpanded;
  const allExpanded = changes.length > 0 && changes.every((change) => isExpanded(change.id));
  const impacts = useRelayReview({ engine }, open && canEdit && !saving);
  const needsTargetCheck =
    engine.name === 'realm' &&
    services.some((service) => service.enabled && !service.pending_delete);

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!submitting) onOpenChange(next);
      }}
    >
      <DialogContent
        title={`审查并发布 ${engine.name}`}
        className="[--dialog-width:600px]"
        description={
          blockReason ||
          `${deletionWarning}发布已保存的草稿可能重启 ${engine.name} 并影响全部服务。保持停止的引擎不会自动启动。`
        }
        onOpenAutoFocus={() => {
          returnFocus.current =
            document.activeElement instanceof HTMLElement ? document.activeElement : null;
        }}
        onCloseAutoFocus={(event) => {
          event.preventDefault();
          returnFocus.current?.focus();
        }}
        footer={
          <>
            <Button variant="secondary" disabled={submitting} onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <EngineOperation
              key={targetCheck + (impacts.review?.snapshot ?? '')}
              onRejected={impacts.retry}
              title="发布配置"
              icon={Send}
              inline
              onBusyChange={setSubmitting}
              confirmVariant={deletionCount > 0 ? 'danger' : 'primary'}
              disabled={
                !impacts.review ||
                !online ||
                !canEdit ||
                saving ||
                blocked.length > 0 ||
                !canOperateEngine(engine) ||
                changes.length === 0
              }
              run={(key) => {
                if (!impacts.review) throw new Error('请重新核实关联线路');
                return onApplyAction(
                  key,
                  needsTargetCheck && targetCheck === 'allow',
                  impacts.review.snapshot,
                );
              }}
              onDone={async () => {
                onOpenChange(false);
                await onDone();
              }}
            />
          </>
        }
      >
        <div className="grid min-w-0 gap-4">
          {blocked.length > 0 && (
            <section aria-label="发布前需处理的授权" className="space-y-2 text-(length:--text-sm)">
              <h3 className="font-medium">发布前需处理的授权</h3>
              <ServiceGrantLinks
                engine={engine}
                services={blocked.map(({ service }) => service)}
                admin={session.user.role === 'admin'}
              />
            </section>
          )}
          {singleEngine && (
            <section aria-label="单引擎资源预算" className="space-y-2 text-(length:--text-sm)">
              <h3 className="font-medium">单引擎资源预算</h3>
              <ul className="flex flex-wrap gap-x-4 gap-y-1 text-(length:--text-xs) tabular-nums">
                {engineBudget(engine, services).map(([label, used, limit]) => (
                  <li
                    key={label}
                    className={
                      used !== undefined && used > limit
                        ? 'text-(--status-warning-text)'
                        : 'text-text-secondary'
                    }
                  >
                    {label} {used ?? '待确认'} / {limit}
                    {used !== undefined && used > limit && '，预计超限'}
                  </li>
                ))}
              </ul>
              <p className="text-(length:--text-xs) text-text-secondary">
                按当前版本估算，超限时请减少配置。实际限制与授权数量以节点 Agent 检查为准。
              </p>
            </section>
          )}
          <RelayImpactReview state={impacts} refresh={onDone} />
          <section aria-label="发布差异" className="min-w-0 space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-2 text-(length:--text-xs) text-text-secondary">
                <span>
                  {engine.published_draft
                    ? `共 ${changes.length} 项变更`
                    : '首次发布，以下配置将发布到节点'}
                </span>
                {addedCount > 0 && (
                  <Badge size="sm" tone="success" className="tabular-nums">
                    新增 {addedCount}
                  </Badge>
                )}
                {modifiedCount > 0 && (
                  <Badge size="sm" tone="warning" className="tabular-nums">
                    修改 {modifiedCount}
                  </Badge>
                )}
                {deletionCount > 0 && (
                  <Badge size="sm" tone="danger" className="tabular-nums">
                    待删除 {deletionCount}
                  </Badge>
                )}
              </div>
              {changes.length > 1 && (
                <Button
                  type="button"
                  size="sm"
                  variant="ghost"
                  className="px-2! text-(length:--text-xs)"
                  onClick={() => {
                    const next = !allExpanded;
                    setExpandedOverrides(
                      Object.fromEntries(changes.map((change) => [change.id, next])),
                    );
                  }}
                >
                  {allExpanded ? '全部收起' : '全部展开'}
                </Button>
              )}
            </div>

            {changes.length === 0 ? (
              <EmptyStates headingLevel={3} title="没有配置变更" />
            ) : (
              <ul className="space-y-2.5">
                {changes.map((change) => {
                  const rows = formatReviewFields(change);
                  const expanded = isExpanded(change.id);
                  return (
                    <li
                      key={change.id}
                      className={`min-w-0 overflow-hidden rounded-(--radius-control) border bg-background ${
                        change.kind === '删除' ? 'border-danger/35' : 'border-border-subtle'
                      }`}
                    >
                      <button
                        type="button"
                        aria-expanded={expanded}
                        onClick={() =>
                          setExpandedOverrides((prev) => ({
                            ...prev,
                            [change.id]: !expanded,
                          }))
                        }
                        className="flex w-full min-w-0 cursor-pointer items-center justify-between gap-3 px-3.5 py-2.5 text-left transition-colors duration-(--duration-instant) hover:bg-(--navigation-hover)"
                      >
                        <span className="flex min-w-0 flex-1 items-center gap-2">
                          <ChevronDown
                            size={15}
                            strokeWidth={1.75}
                            aria-hidden="true"
                            className={`shrink-0 text-text-muted transition-transform duration-(--duration-fast) ease-(--ease-standard) motion-reduce:transition-none ${
                              expanded ? 'rotate-0' : '-rotate-90'
                            }`}
                          />
                          <span
                            className="min-w-0 truncate text-(length:--text-sm) font-medium text-foreground"
                            title={change.name}
                          >
                            {change.name}
                          </span>
                        </span>
                        <span className="flex shrink-0 items-center gap-2">
                          {!expanded && (
                            <span className="text-(length:--text-xs) text-text-muted tabular-nums">
                              {rows.length} 项
                            </span>
                          )}
                          <Badge size="sm" tone={changeTone(change.kind)}>
                            {change.kind === '删除' ? '待删除' : change.kind}
                          </Badge>
                        </span>
                      </button>

                      {expanded && (
                        <dl className="divide-y divide-border-subtle border-t border-border-subtle text-(length:--text-xs)">
                          {rows.map((row) => (
                            <div
                              key={row.label}
                              className="grid min-w-0 grid-cols-[5.5rem_minmax(0,1fr)] items-baseline gap-3 px-3.5 py-2 sm:grid-cols-[6.5rem_minmax(0,1fr)]"
                            >
                              <dt className="text-text-secondary">{row.label}</dt>
                              {change.kind === '修改' ? (
                                <dd
                                  className={`flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 ${
                                    row.mono ? 'font-mono tabular-nums' : ''
                                  }`}
                                >
                                  <span className="min-w-0 wrap-anywhere text-text-muted line-through decoration-text-muted/60">
                                    <span className="sr-only">发布前：</span>
                                    {row.before}
                                  </span>
                                  <ArrowRight
                                    size={13}
                                    strokeWidth={1.75}
                                    aria-hidden="true"
                                    className="shrink-0 text-text-muted"
                                  />
                                  <span className="min-w-0 wrap-anywhere font-medium text-foreground">
                                    <span className="sr-only">发布后：</span>
                                    {row.value}
                                  </span>
                                </dd>
                              ) : (
                                <dd
                                  className={`min-w-0 wrap-anywhere text-foreground ${
                                    row.mono ? 'font-mono tabular-nums' : ''
                                  }`}
                                >
                                  {row.fullValue ? (
                                    <Tooltip
                                      content={
                                        <span className="font-mono break-all">{row.fullValue}</span>
                                      }
                                      openOnClick
                                    >
                                      <button
                                        type="button"
                                        className="inline-flex max-w-full cursor-pointer items-center rounded text-left font-mono text-foreground underline decoration-border-strong decoration-dotted underline-offset-4 hover:decoration-foreground"
                                      >
                                        <span className="truncate">{row.value}</span>
                                      </button>
                                    </Tooltip>
                                  ) : (
                                    row.value
                                  )}
                                </dd>
                              )}
                            </div>
                          ))}
                        </dl>
                      )}
                    </li>
                  );
                })}
              </ul>
            )}
          </section>

          {needsTargetCheck && (
            <div className="min-w-0 space-y-3 border-t border-border-subtle pt-4 [&_small]:text-text-secondary!">
              <RadioGroup
                label="转发目标检查"
                value={targetCheck}
                onValueChange={(value) => {
                  if (!submitting) setTargetCheck(value);
                }}
                options={[
                  { value: 'required', label: '目标可达时才发布' },
                  {
                    value: 'allow',
                    label: '目标暂不可达时仍发布',
                    description: '目标恢复后才能转发流量。',
                  },
                ]}
              />
            </div>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
