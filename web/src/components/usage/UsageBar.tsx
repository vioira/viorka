import { motion, type UseInViewOptions, useReducedMotion } from 'motion/react';
import { memo } from 'react';
import { AnimatedCounter } from '@/components/arc/animated-counter/animated-counter';
import { motionTokens } from '@/components/arc/lib/motion-tokens';
import { useMobileViewport } from '@/hooks/use-mobile-viewport';
import { usageColor } from '@/utils/usage-tone';

const percentDigits = new Intl.NumberFormat('en-US', {
  minimumFractionDigits: 1,
  maximumFractionDigits: 1,
});

// The node overview opts into the same entrance on every screen. Other mobile
// readings stay static so intermediate digits never obscure a live sample.
export function UsagePercent({
  value,
  animateOnView = false,
  viewMargin,
}: {
  value?: number;
  animateOnView?: boolean;
  viewMargin?: UseInViewOptions['margin'];
}) {
  const mobile = useMobileViewport();
  const reduceMotion = useReducedMotion();
  if (value === undefined || !Number.isFinite(value) || value < 0) return '未知';
  const rollOnView = animateOnView && !reduceMotion;
  if (!mobile || rollOnView)
    return (
      <AnimatedCounter
        value={value}
        decimals={1}
        suffix="%"
        animateOnView={rollOnView}
        viewMargin={viewMargin}
      />
    );
  return (
    <span className="inline-flex font-title leading-none tracking-(--tracking-display) tabular-nums max-[23rem]:text-(length:--text-xl)">
      {percentDigits.format(value)}%
    </span>
  );
}

export const UsageBar = memo(function UsageBar({
  value,
  label,
}: {
  value?: number;
  label?: string;
}) {
  const reduceMotion = useReducedMotion();
  const mobile = useMobileViewport();
  const percent =
    value !== undefined && Number.isFinite(value) && value >= 0 ? Math.min(value, 100) : undefined;
  return (
    <span
      role="progressbar"
      aria-hidden={label ? undefined : true}
      aria-label={label ?? '使用率'}
      aria-valuenow={label ? percent : undefined}
      aria-valuetext={
        label ? (percent === undefined ? '未知' : `${value?.toFixed(1)}%`) : undefined
      }
      className="block h-1.5 w-full overflow-hidden rounded-full bg-(--usage-track)"
    >
      {percent !== undefined && (
        <motion.span
          className="block h-full w-full origin-left rounded-full sm:will-change-transform"
          style={{ backgroundColor: usageColor(percent) }}
          initial={false}
          animate={{ scaleX: percent / 100 }}
          transition={mobile || reduceMotion ? { duration: 0 } : motionTokens.spring.smooth}
        />
      )}
    </span>
  );
});
