import { ExternalLink } from 'lucide-react';
import { subscriptionFormats } from '@/api/subscriptions';
import { Button } from '@/components/arc/button/button';
import { clientFormatMeta, type PortalFormatKey } from '@/utils/subscription-import';

export default function SubscriptionImportButton({
  format,
  url,
  name,
}: {
  format: PortalFormatKey;
  url: string;
  name: string;
}) {
  const scheme = url && clientFormatMeta[format].buildDeepLink?.(url, name);
  if (!scheme) return null;
  const label = subscriptionFormats.find((option) => option.value === format)?.label;
  return (
    <Button variant="secondary" type="button" onClick={() => window.location.assign(scheme)}>
      <ExternalLink size={15} strokeWidth={1.75} aria-hidden="true" />
      一键导入到 {label}
    </Button>
  );
}
