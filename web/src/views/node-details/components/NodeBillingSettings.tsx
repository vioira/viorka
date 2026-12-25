import NodeBillingFields from '@/components/node-billing-fields';
import type { BillingDraft } from './node-billing-draft';

export default function NodeBillingSettings({
  form,
  setDraft,
  pending,
}: {
  form: BillingDraft;
  setDraft: (draft: BillingDraft) => void;
  pending: boolean;
}) {
  return (
    <section aria-labelledby="billing-heading" className="space-y-3">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h2 id="billing-heading" className="text-(length:--text-base) font-medium text-foreground">
          费用与续期
        </h2>
        <span className="text-(length:--text-xs) text-text-secondary">需点击底部保存生效</span>
      </div>

      <NodeBillingFields
        value={form}
        onChange={(next) => setDraft({ ...form, ...next })}
        disabled={pending}
      />
    </section>
  );
}
