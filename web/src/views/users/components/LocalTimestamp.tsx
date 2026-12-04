import { useEffect, useState } from 'react';
import { formatLocalTimestamp, formatUtcTimestamp } from '../roles';

/** Renders an ISO timestamp safely on initial render, then formats in the browser's local timezone. */
export default function LocalTimestamp({
  value,
  compact = false,
  className,
}: {
  value: string;
  compact?: boolean;
  className?: string;
}) {
  const [label, setLabel] = useState(() => formatUtcTimestamp(value));

  useEffect(() => {
    setLabel(formatLocalTimestamp(value, compact));
  }, [value, compact]);

  return (
    <time
      dateTime={value}
      title={value}
      className={['tabular-nums', className].filter(Boolean).join(' ')}
    >
      {label}
    </time>
  );
}
