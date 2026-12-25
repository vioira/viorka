import type { NodeBilling } from '@/api/node-billing';
import type { BillingUpdate } from '@/api/node-settings';
import { billingSettings, billingValues } from '@/utils/node-billing';

export function editBilling(base: NodeBilling) {
  return { base, ...billingValues(base) };
}

export type BillingDraft = ReturnType<typeof editBilling>;

// The amount, currency and period describe one price and must move together.
export function rebaseBillingDraft(draft: BillingDraft, latest: NodeBilling): BillingDraft {
  const original = editBilling(draft.base);
  const rebased = editBilling(latest);
  const { price, currency, period } = draft.fee;
  if (
    price !== original.fee.price ||
    (price && (currency !== original.fee.currency || period !== original.fee.period))
  ) {
    rebased.fee = draft.fee;
  }
  if (draft.expiry !== original.expiry) {
    rebased.expiry = draft.expiry;
  }
  return rebased;
}

export function billingDirty(draft: BillingDraft) {
  const original = editBilling(draft.base);
  return (
    draft.fee.price !== original.fee.price ||
    (!!draft.fee.price &&
      (draft.fee.currency !== original.fee.currency || draft.fee.period !== original.fee.period)) ||
    draft.expiry !== original.expiry
  );
}

export function billingUpdate(draft: BillingDraft): BillingUpdate {
  const keepExpiry = draft.expiry === editBilling(draft.base).expiry;
  return {
    expected_revision: draft.base.revision,
    ...billingSettings({ fee: draft.fee, expiry: keepExpiry ? '' : draft.expiry }),
    ...(keepExpiry && { keep_expiry: true }),
  };
}
