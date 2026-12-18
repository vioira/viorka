import type { ReactNode } from 'react';
import skeletonStyles from '@/components/arc/skeleton/skeleton.module.css';
import { useInitialSkeletonVisible } from '@/components/initial-skeleton';

export const fill = 'rounded-(--radius-control) bg-(--skeleton-fill)';

// Reserve the line box even when adjacent readings wrap onto separate lines.
export function TextBar({ className }: { className: string }) {
  return (
    <span className={`flex h-[1lh] items-center ${className}`}>
      <span className={`h-[0.8em] w-full ${fill} ${skeletonStyles.pulse}`} />
    </span>
  );
}

export function StatusSkeleton({
  label,
  className,
  children,
}: {
  label: string;
  className: string;
  children: ReactNode;
}) {
  const visible = useInitialSkeletonVisible();
  return (
    <div
      role="status"
      aria-label={label}
      aria-busy="true"
      className={visible ? undefined : 'invisible'}
    >
      <div inert className={className}>
        {children}
      </div>
    </div>
  );
}
