import { CalendarDays, ChartLine } from 'lucide-react';
import { lazy, type ReactNode, Suspense, useState } from 'react';
import type { DailyTrafficDays } from '@/api/public-status';
import type { DailyTrafficRecord } from '@/api/telemetry';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogContent, DialogTrigger } from '@/components/arc/dialog/dialog';
import { Tooltip } from '@/components/arc/tooltip/tooltip';
import InitialSkeleton from '@/components/initial-skeleton';

const TrafficHistory = lazy(() => import('./TrafficHistory'));

export type TrafficSource = {
  nodeId: string;
  live?: DailyTrafficRecord | null;
} & ({ scope: 'console' } | { scope: 'public'; days: Exclude<DailyTrafficDays, 0> });

type Props = TrafficSource & {
  name: string;
  children?: ReactNode;
  tooltip?: string;
  // Only the non-interactive remaining-traffic strip on public list cards expands the hit area.
  remainingStrip?: boolean;
};

export default function DailyTrafficDialog({
  name,
  children,
  tooltip,
  remainingStrip,
  ...source
}: Props) {
  const [open, setOpen] = useState(false);
  const label = `查看${name}的每日流量`;
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <Tooltip content={tooltip ? `${tooltip}，点击查看每日流量` : '查看每日流量'}>
        {children != null || remainingStrip ? (
          <DialogTrigger
            aria-label={label}
            aria-description={tooltip}
            data-card-interactive="1"
            className={`inline-flex shrink-0 cursor-pointer items-center gap-1 rounded-(--radius-control) text-(length:--text-xs) text-text-secondary hover:text-foreground ${remainingStrip ? "after:absolute after:inset-0 after:content-['']" : '-my-1 min-h-7 font-medium tabular-nums hover:underline'}`}
          >
            {children}
            <ChartLine size={14} strokeWidth={1.75} aria-hidden="true" />
          </DialogTrigger>
        ) : (
          <DialogTrigger asChild>
            <Button
              type="button"
              variant="ghost"
              size="sm"
              aria-label={label}
              className="min-w-(--control-height-sm) px-2!"
            >
              <CalendarDays size={16} strokeWidth={1.75} aria-hidden="true" />
              <span className="@max-[14rem]/resource:hidden">每日流量</span>
            </Button>
          </DialogTrigger>
        )}
      </Tooltip>
      <DialogContent
        title="每日流量"
        description={source.scope === 'public' ? `${name}（公开近 ${source.days} 天）` : name}
        className="h-204! [--dialog-width:800px] sm:h-184!"
      >
        {open && (
          <Suspense fallback={<InitialSkeleton label="正在加载每日流量" lines={8} />}>
            <TrafficHistory {...source} onAccessLost={() => setOpen(false)} />
          </Suspense>
        )}
      </DialogContent>
    </Dialog>
  );
}
