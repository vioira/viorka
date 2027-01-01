import type { Segment } from '@/components/arc/segmented-control/segmented-control';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import { Select } from '@/components/arc/select/select';
import { RefreshButton } from '@/components/refresh-button';
import { useMobileViewport } from '@/hooks/use-mobile-viewport';

const focusOptions = [
  { value: 'all', label: '全部' },
  { value: 'network', label: '网络与线路' },
  { value: 'system', label: '系统资源' },
] as const;

export type ObservationFocus = (typeof focusOptions)[number]['value'];

export function ObservationControls({
  range,
  options,
  onRangeChange,
  focus,
  onFocusChange,
  onRefresh,
  loading,
  windowText,
}: {
  range: string;
  options: Segment[];
  onRangeChange: (value: string) => void;
  focus: ObservationFocus;
  onFocusChange: (value: ObservationFocus) => void;
  onRefresh: () => void;
  loading?: boolean;
  windowText?: string;
}) {
  const mobile = useMobileViewport();
  const blocked = options.some((option) => option.value === range && option.disabled);
  const control = {
    label: '观测时间范围',
    value: range,
    options,
    onValueChange: (value: string) => {
      if (value !== range) onRangeChange(value);
    },
  };
  return (
    <>
      <div className="flex min-w-0 flex-wrap items-center gap-2 max-sm:w-full sm:gap-3">
        <h2 className="v-card-title max-sm:mr-auto">数据观测</h2>
        {mobile ? (
          <div className="w-28">
            <Select {...control} hideLabel />
          </div>
        ) : (
          <SegmentedControl {...control} />
        )}
        {!blocked && range !== 'live' && (
          <RefreshButton label="刷新历史" loading={loading} onClick={onRefresh} />
        )}
        {windowText && (
          <span
            className="text-(length:--text-xs) text-text-secondary tabular-nums max-sm:w-full"
            role="status"
          >
            {windowText}
          </span>
        )}
      </div>
      {!blocked && (
        <SegmentedControl
          className="max-sm:w-full max-sm:[&>div]:w-full max-sm:[&_button]:grow!"
          label="观测指标分组"
          value={focus}
          onValueChange={(value) => onFocusChange(value as ObservationFocus)}
          options={[...focusOptions]}
        />
      )}
    </>
  );
}
