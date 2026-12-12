import { ExternalLink } from 'lucide-react';
import { subscriptionFormats } from '@/api/subscriptions';
import { Button } from '@/components/arc/button/button';
import { clientFormatMeta, type PortalFormatKey } from '@/utils/subscription-import';

export default function SubscriptionImportButton({
  disabled = false,
  format,
  url,
  name,
}: {
  disabled?: boolean;
  format: PortalFormatKey;
  url: string;
  name: string;
}) {
  const buildDeepLink = clientFormatMeta[format].buildDeepLink;
  if (!url || !buildDeepLink) return null;
  const label = subscriptionFormats.find((option) => option.value === format)?.label;
  return (
    <Button
      variant="secondary"
      type="button"
      disabled={disabled}
      onClick={() => {
        if (!disabled) window.location.assign(buildDeepLink(url, name));
      }}
    >
      <ExternalLink size={15} strokeWidth={1.75} aria-hidden="true" />
      一键导入到 {label}
    </Button>
  );
}
