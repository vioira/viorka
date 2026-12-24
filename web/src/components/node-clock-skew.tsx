import { Badge } from '@/components/arc/badge/badge';

export function NodeClockSkew({ seconds }: { seconds?: number | null }) {
  if (!seconds || !Number.isSafeInteger(seconds)) return null;
  return (
    <Badge tone="warning" size="sm" className="tabular-nums" role="status">
      {`节点时钟比面板${seconds > 0 ? '快' : '慢'}约 ${Math.abs(seconds)} 秒`}
    </Badge>
  );
}
