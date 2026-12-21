import { createContext, useContext } from 'react';
import type { DailyTrafficDays, StatusNode } from '@/api/public-status';
import DailyTrafficDialog from '@/components/daily-traffic';

// Cached snapshots and editor previews never grant anonymous history access.
export const PublicDailyTrafficDays = createContext<DailyTrafficDays>(0);

export default function PublicDailyTraffic({
  node,
  remainingStrip,
}: {
  node: StatusNode;
  remainingStrip?: boolean;
}) {
  const days = useContext(PublicDailyTrafficDays);
  if (!days) return null;
  return (
    <DailyTrafficDialog
      key={`${node.id}:${days}`}
      scope="public"
      days={days}
      nodeId={node.id}
      name={node.alias}
      live={node.daily}
      remainingStrip={remainingStrip}
    />
  );
}
