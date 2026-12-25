import { billingPeriods, type NodeBilling } from '@/api/node-billing';
import { Input } from '@/components/arc/input/input';
import { Select } from '@/components/arc/select/select';
import { DateField } from '@/components/date-time-fields';
import type { BillingValues } from '@/utils/node-billing';

const currencies = [
  { value: 'USD', label: 'USD（美元 $）' },
  { value: 'CNY', label: 'CNY（人民币￥）' },
  { value: 'EUR', label: 'EUR（欧元€）' },
  { value: 'JPY', label: 'JPY（日元¥）' },
] satisfies { value: NonNullable<NodeBilling['currency']>; label: string }[];
const currencyCodes = currencies.map(({ value }) => ({ value, label: value }));
const periods = Object.entries(billingPeriods).map(([value, label]) => ({ value, label }));

export default function NodeBillingFields({
  value,
  onChange,
  disabled,
  compact = false,
}: {
  value: BillingValues;
  onChange: (value: BillingValues) => void;
  disabled: boolean;
  compact?: boolean;
}) {
  const { fee, expiry } = value;
  const timeZone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  const updateFee = (key: keyof BillingValues['fee'], next: string) =>
    onChange({ ...value, fee: { ...fee, [key]: next } });
  const feeFields = (
    <>
      <div className={compact ? 'col-span-2 md:col-span-1' : 'col-span-2 sm:col-span-1'}>
        <Input
          label="每期总价"
          inputMode={fee.currency === 'JPY' ? 'numeric' : 'decimal'}
          value={fee.price}
          placeholder="未设置"
          maxLength={22}
          disabled={disabled}
          onChange={(event) => updateFee('price', event.target.value)}
        />
      </div>
      <Select
        label="货币"
        placeholder="未设置"
        options={compact ? currencyCodes : currencies}
        value={fee.price ? fee.currency : ''}
        disabled={disabled || !fee.price}
        onValueChange={(next) => updateFee('currency', next)}
      />
      <Select
        label="计费周期"
        placeholder="未设置"
        options={periods}
        value={fee.price ? fee.period : ''}
        disabled={disabled || !fee.price}
        onValueChange={(next) => updateFee('period', next)}
      />
    </>
  );
  const date = (
    <DateField
      label="到期日期"
      placeholder="永不过期"
      className={compact ? 'col-span-2 md:col-span-1' : 'max-w-md'}
      disabled={disabled}
      value={expiry}
      onChange={(expiry) => onChange({ ...value, expiry })}
    />
  );
  const hint = (
    <p className="text-balance wrap-anywhere text-(length:--text-xs) text-text-secondary tabular-nums">
      到期日期留空表示永不过期。到期时间为 {timeZone} 时区当天 23:59:59。
    </p>
  );

  if (compact) {
    return (
      <div className="space-y-2">
        <div className="grid min-w-0 grid-cols-2 gap-4 md:grid-cols-[minmax(0,1fr)_6.25rem_6.25rem_13rem] [&_button]:border-text-muted! [&_input]:border-text-muted! [&_input]:placeholder:text-text-secondary! [&_input:focus]:border-(--accent-strong)! [&_[data-placeholder]]:text-text-secondary!">
          {feeFields}
          {date}
        </div>
        {hint}
      </div>
    );
  }
  return (
    <div className="divide-y-[1px] divide-border rounded-(--radius-surface) border-[1px] border-border bg-surface">
      <div className="grid min-w-0 grid-cols-2 gap-4 p-4 sm:grid-cols-[2fr_1fr_1fr] sm:px-5">
        {feeFields}
      </div>
      <div className="space-y-2 p-4 sm:px-5">
        {date}
        {hint}
      </div>
    </div>
  );
}
