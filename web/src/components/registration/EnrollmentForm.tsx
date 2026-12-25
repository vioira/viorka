import { ChevronDown } from 'lucide-react';
import { type ReactNode, type Ref, useRef, useState } from 'react';
import { ApiError } from '@/api/client';
import { billingPeriods } from '@/api/node-billing';
import { nodeKind } from '@/api/nodes';
import type { Catalog, Category } from '@/api/public-status';
import type { EnrollmentSettings, NodeKind } from '@/api/registration-tokens';
import { defaultTrafficSettings } from '@/api/traffic';
import { Input } from '@/components/arc/input/input';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import { TimeField, TimeZoneField } from '@/components/date-time-fields';
import NodeBillingFields from '@/components/node-billing-fields';
import {
  MAX_CATEGORY_ITEMS,
  validateCategoryDraftName,
} from '@/components/node-classification/category-mutations';
import { useCategoryCatalog } from '@/components/node-classification/use-category-catalog';
import {
  BillingInputError,
  type BillingValues,
  billingSettings,
  billingValues,
} from '@/utils/node-billing';
import {
  TrafficCycleError,
  type TrafficValues,
  trafficSettings,
  trafficValues,
} from '@/utils/traffic-settings';
import { categoryStillMatches, EnrollmentCategories } from './EnrollmentCategories';

const kinds = ['vps', 'nat'].map((value) => ({ value, label: nodeKind(value) }));
const directions = [
  { value: 'both', label: '双向' },
  { value: 'outbound', label: '仅上行' },
  { value: 'inbound', label: '仅下行' },
];

function billingSummary({ fee, expiry }: BillingValues) {
  const period = billingPeriods[Number(fee.period) as keyof typeof billingPeriods];
  const price =
    fee.price &&
    (fee.currency && period ? `${fee.currency} ${fee.price} / ${period}` : '费用待补全');
  return [price, expiry && `${expiry} 到期`].filter(Boolean).join('，') || '未设置';
}

function EnrollmentDetails({
  ref,
  label,
  summary,
  note,
  children,
}: {
  ref: Ref<HTMLDetailsElement>;
  label: string;
  summary: string;
  note?: string;
  children: ReactNode;
}) {
  return (
    <details
      ref={ref}
      className="group min-w-0 tabular-nums"
      onToggle={(event) => {
        if (event.currentTarget.open) event.currentTarget.scrollIntoView({ block: 'nearest' });
      }}
    >
      <summary className="flex min-h-11 cursor-pointer list-none items-center gap-3 rounded-(--radius-control) text-left [&::-webkit-details-marker]:hidden">
        <span className="shrink-0 font-medium">{label}</span>
        <span className="line-clamp-2 min-w-0 flex-1 text-right text-(length:--text-xs) text-balance wrap-anywhere text-text-secondary group-open:hidden">
          {summary}
        </span>
        {note && (
          <span className="hidden min-w-0 flex-1 text-right text-(length:--text-xs) text-text-secondary group-open:block">
            {note}
          </span>
        )}
        <ChevronDown
          size={16}
          aria-hidden="true"
          className="ml-auto shrink-0 text-text-secondary group-open:rotate-180"
        />
      </summary>
      <div className="pt-2 sm:pt-3">{children}</div>
    </details>
  );
}

export function enrollmentSettings(
  domain: string,
  flow: TrafficValues,
  selected: Category[],
  catalog: Catalog | null,
  billing?: BillingValues,
): EnrollmentSettings {
  const settings: EnrollmentSettings = {};
  if (domain.trim()) settings.domain = domain.trim();
  if (billing && (billing.fee.price || billing.expiry)) settings.billing = billingSettings(billing);
  const traffic = trafficSettings(flow);
  const keys = Object.keys(defaultTrafficSettings) as (keyof typeof traffic)[];
  if (keys.some((key) => traffic[key] !== defaultTrafficSettings[key])) settings.traffic = traffic;
  if (selected.length) {
    if (!catalog) throw new Error('请重新读取分组与标签。');
    const items = [...catalog.items];
    settings.categories = {
      revision: catalog.revision,
      items: selected.map((item) => {
        const { kind, id, name } = item;
        if (id) {
          if (!categoryStillMatches(items, item)) {
            throw new Error('所选分组或标签已变化，请移除后重新选择。');
          }
          return { kind, id };
        }
        if (items.length >= MAX_CATEGORY_ITEMS)
          throw new Error(`分组与标签总数已达 ${MAX_CATEGORY_ITEMS} 项。`);
        const error = validateCategoryDraftName(items, kind, name);
        if (error) throw new Error(error);
        items.push(item);
        return { kind, name };
      }),
    };
  }
  return settings;
}

export default function EnrollmentForm({
  formId,
  pending,
  catalogState,
  onGenerate,
  reportError,
}: {
  formId: string;
  pending: boolean;
  catalogState?: ReturnType<typeof useCategoryCatalog>;
  onGenerate: (name: string, kind: NodeKind, settings: EnrollmentSettings) => Promise<void>;
  reportError: (message: string) => void;
}) {
  const localCatalog = useCategoryCatalog(!catalogState);
  const categories = catalogState ?? localCatalog;
  const [name, setName] = useState('');
  const [kind, setKind] = useState<NodeKind>('vps');
  const [domain, setDomain] = useState('');
  const [selected, setSelected] = useState<Category[]>([]);
  const [billing, setBilling] = useState(() => billingValues());
  const [flow, setFlow] = useState(() => trafficValues());
  const nameField = useRef<HTMLInputElement>(null);
  const rental = useRef<HTMLDetailsElement>(null);
  const cycle = useRef<HTMLDetailsElement>(null);

  async function submit() {
    if (pending) return;
    const trimmed = name.trim();
    if (!trimmed || new TextEncoder().encode(trimmed).length > 128 || /\p{Cc}/u.test(trimmed)) {
      nameField.current?.focus();
      reportError('节点名称须为 1 到 128 字节，且不能包含控制字符。');
      return;
    }
    try {
      const settings = enrollmentSettings(domain, flow, selected, categories.catalog, billing);
      await onGenerate(trimmed, kind, settings);
    } catch (cause) {
      if (
        rental.current &&
        (cause instanceof BillingInputError ||
          (cause instanceof ApiError && cause.code === 'invalid_billing'))
      ) {
        rental.current.open = true;
        rental.current.scrollIntoView({ block: 'nearest' });
      }
      if (
        cycle.current &&
        (cause instanceof TrafficCycleError ||
          (cause instanceof ApiError && cause.code === 'invalid_traffic'))
      ) {
        cycle.current.open = true;
      }
      if (cause instanceof ApiError && cause.code === 'category_conflict') {
        void categories.refresh();
      }
      const message = cause instanceof Error ? cause.message : '无法生成令牌。';
      reportError(
        cause instanceof ApiError && cause.kind !== 'http'
          ? `${message} 创建结果可能未知，请先核对节点列表，避免重复提交。`
          : message,
      );
    }
  }

  const inputClass =
    'min-w-0 border-text-muted! placeholder:text-text-secondary! focus:border-(--accent-strong)!';
  return (
    <form
      id={formId}
      noValidate
      onSubmit={(event) => {
        event.preventDefault();
        void submit();
      }}
    >
      <fieldset
        disabled={pending}
        className="min-w-0 space-y-3 sm:space-y-4 [&_label]:text-text-secondary! [&_[id$=-description]]:text-text-secondary!"
      >
        <div className="grid min-w-0 items-start gap-3 sm:grid-cols-2 sm:gap-4">
          <Input
            ref={nameField}
            label="节点名称"
            placeholder="例如 jp-nat-03"
            className={inputClass}
            value={name}
            onChange={(event) => setName(event.target.value)}
            required
            maxLength={128}
          />
          <div className="flex flex-wrap items-center justify-between gap-2 sm:grid sm:justify-items-start">
            <span className="font-medium text-text-secondary">节点类型</span>
            <SegmentedControl
              label="节点类型"
              options={kinds}
              value={kind}
              onValueChange={(value) => setKind(value as NodeKind)}
            />
          </div>
          <div className="sm:col-span-2">
            <Input
              label="节点域名"
              className={inputClass}
              placeholder="留空使用节点公网 IP"
              value={domain}
              maxLength={254}
              autoCapitalize="none"
              autoComplete="off"
              spellCheck={false}
              onChange={(event) => setDomain(event.target.value)}
            />
          </div>
        </div>
        <EnrollmentCategories
          catalogState={categories}
          selected={selected}
          onChange={setSelected}
        />
        <div className="border-t border-border pt-1 sm:pt-2 [&_summary]:text-(length:--text-base)">
          <EnrollmentDetails ref={rental} label="费用与续期" summary={billingSummary(billing)}>
            <NodeBillingFields value={billing} onChange={setBilling} disabled={pending} compact />
          </EnrollmentDetails>
        </div>
        <section
          className="min-w-0 space-y-3 border-t border-border pt-2 tabular-nums sm:space-y-4 sm:pt-4"
          aria-labelledby={`${formId}-traffic`}
        >
          <h3 id={`${formId}-traffic`} className="text-(length:--text-base) font-medium">
            流量与配额
          </h3>
          <div className="grid min-w-0 items-start gap-3 sm:grid-cols-2 sm:gap-4">
            <Input
              label="每周期流量额度（GB）"
              inputMode="decimal"
              className={inputClass}
              value={flow.quota}
              onFocus={(event) => event.currentTarget.select()}
              onChange={(event) => setFlow({ ...flow, quota: event.target.value })}
              description="0 表示不限额，额度仅用于用量提示。"
            />
            <div className="flex min-w-0 flex-wrap items-center justify-between gap-2 sm:grid sm:justify-items-start">
              <span className="font-medium text-text-secondary">流量计费方式</span>
              <SegmentedControl
                label="流量计费方式"
                value={flow.billing}
                options={directions}
                onValueChange={(billing) =>
                  setFlow({ ...flow, billing: billing as TrafficValues['billing'] })
                }
              />
            </div>
          </div>
          <EnrollmentDetails
            ref={cycle}
            label="账期与网卡"
            summary={`每月 ${flow.day} 日 ${flow.time} ${flow.timezone} 重置，${flow.interfaces.trim() || '默认网卡'}`}
            note="当月无对应日期时，按月末重置。"
          >
            <div className="grid min-w-0 items-start gap-4 sm:grid-cols-2">
              <div className="grid min-w-0 grid-cols-2 items-start gap-3">
                <Input
                  label="每月重置日期"
                  className={inputClass}
                  type="number"
                  min={1}
                  max={31}
                  step={1}
                  required
                  value={flow.day}
                  onChange={(event) => setFlow({ ...flow, day: event.target.value })}
                />
                <TimeField
                  label="重置时间"
                  disabled={pending}
                  value={flow.time}
                  onChange={(time) => setFlow({ ...flow, time })}
                />
              </div>
              <TimeZoneField
                label="计费时区"
                disabled={pending}
                value={flow.timezone}
                onChange={(timezone) => setFlow({ ...flow, timezone })}
              />
              <div className="sm:col-span-2">
                <Input
                  label="统计网卡"
                  className={inputClass}
                  value={flow.interfaces}
                  placeholder="例如 eth0,eth1"
                  description="多个网卡以逗号分隔，留空使用默认过滤规则。"
                  onChange={(event) => setFlow({ ...flow, interfaces: event.target.value })}
                />
              </div>
            </div>
          </EnrollmentDetails>
        </section>
      </fieldset>
    </form>
  );
}
