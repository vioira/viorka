import { RefreshCw } from 'lucide-react';
import type { ComponentPropsWithRef } from 'react';
import { Button } from '@/components/arc/button/button';
import { Tooltip } from '@/components/arc/tooltip/tooltip';

type RefreshButtonProps = Pick<
  ComponentPropsWithRef<typeof Button>,
  'ref' | 'loading' | 'disabled'
> & {
  label: string;
  tooltip?: string;
  size?: 'sm' | 'md';
  variant?: 'secondary' | 'ghost';
  onClick: () => void;
};

export function RefreshButton({
  label,
  tooltip = label,
  size = 'md',
  variant = 'secondary',
  ...props
}: RefreshButtonProps) {
  return (
    <Tooltip content={tooltip}>
      <Button
        {...props}
        type="button"
        aria-label={label}
        variant={variant}
        size={size}
        className={`shrink-0 px-0! ${
          size === 'sm' ? 'size-(--control-height-sm)' : 'size-(--control-height-md)'
        } ${variant === 'secondary' ? 'border-text-muted/85!' : ''}`}
      >
        <RefreshCw size={16} strokeWidth={1.75} aria-hidden="true" />
      </Button>
    </Tooltip>
  );
}
