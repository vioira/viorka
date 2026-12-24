import { ChartLine } from 'lucide-react';
import { lazy, Suspense, useState } from 'react';
import type { ReadMemberTraffic, TrafficKind } from '@/api/member-traffic';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogContent, DialogTrigger } from '@/components/arc/dialog/dialog';
import InitialSkeleton from '@/components/initial-skeleton';

const TrafficHistory = lazy(() => import('./TrafficHistory'));

interface Props {
  name: string;
  initialKind: TrafficKind;
  read: ReadMemberTraffic;
  onAccessLost?: () => void;
}

export default function MemberTrafficDialog({ name, initialKind, read, onAccessLost }: Props) {
  const [open, setOpen] = useState(false);
  const kind = initialKind === 'relay' ? '独享中转额度' : '订阅额度';
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button type="button" size="sm" variant="secondary" aria-label={`查看流量，${kind}`}>
          <ChartLine size={16} strokeWidth={1.75} aria-hidden="true" />
          查看流量
        </Button>
      </DialogTrigger>
      <DialogContent
        title="流量历史"
        description={name}
        className="h-200! [--dialog-width:760px] sm:h-180!"
      >
        {open && (
          <Suspense fallback={<InitialSkeleton label="正在加载流量历史" lines={8} />}>
            <TrafficHistory
              initialKind={initialKind}
              read={read}
              onAccessLost={() => {
                setOpen(false);
                onAccessLost?.();
              }}
            />
          </Suspense>
        )}
      </DialogContent>
    </Dialog>
  );
}
