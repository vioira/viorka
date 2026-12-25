import {
  type BillingSettings,
  billingCurrencies,
  billingPeriods,
  type NodeBilling,
} from '@/api/node-billing';
import { localDate } from './node-assets';

export function billingValues(base?: NodeBilling) {
  return {
    fee: {
      price: base?.price ?? '',
      currency: base?.currency ?? '',
      period: String(base?.period_months ?? ''),
    },
    expiry: base?.expires_at ? localDate(new Date(base.expires_at)) : '',
  };
}

export type BillingValues = ReturnType<typeof billingValues>;
export class BillingInputError extends Error {}

export function billingSettings({ fee, expiry }: BillingValues): BillingSettings {
  const { price, currency, period } = fee;
  const settings: BillingSettings = {};
  if (expiry) {
    settings.expires_on = expiry;
    settings.time_zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  }
  if (!price) return settings;
  if (
    !billingCurrencies.includes(currency as NonNullable<NodeBilling['currency']>) ||
    !Object.hasOwn(billingPeriods, period)
  )
    throw new BillingInputError('填写价格时，请选择货币和计费周期。');
  if (!(currency === 'JPY' ? /^\d{1,19}$/ : /^\d{1,19}(\.\d{1,2})?$/).test(price))
    throw new BillingInputError(
      currency === 'JPY' ? '日元价格须为非负整数。' : '请输入非负价格，最多保留两位小数。',
    );
  const [whole, fraction = ''] = price.split('.');
  const minor = currency === 'JPY' ? whole : whole + fraction.padEnd(2, '0');
  if (BigInt(minor) > 9223372036854775807n)
    throw new BillingInputError('每期总价超出支持范围，请核对金额。');
  return {
    ...settings,
    price,
    currency: currency as NodeBilling['currency'],
    period_months: Number(period) as NodeBilling['period_months'],
  };
}
