import { ChevronLeft, ChevronRight } from 'lucide-react';
import { Button } from '@/components/arc/button/button';
import { shiftMonth } from '@/components/daily-traffic/days';
import { DateField } from '@/components/date-time-fields';
import { shiftDay } from './history';

interface Props {
  label: string;
  month?: boolean;
  min: string;
  max: string;
  value: string;
  today: string;
  onChange: (value: string) => void;
}

export default function CalendarNavigation({
  label,
  month,
  min,
  max,
  value,
  today,
  onChange,
}: Props) {
  const shift = month ? shiftMonth : shiftDay;
  return (
    <div className="flex max-w-full items-center gap-1 max-sm:order-last max-sm:mx-auto">
      <Button
        type="button"
        variant="ghost"
        size="sm"
        className="px-2!"
        aria-label={month ? '上个月' : '前一天'}
        disabled={value <= min}
        onClick={() => onChange(shift(value, -1))}
      >
        <ChevronLeft size={16} aria-hidden="true" />
      </Button>
      <DateField
        className="w-44 min-w-0"
        precision={month ? 'month' : 'day'}
        format={month ? undefined : { year: 'numeric', month: '2-digit', day: '2-digit' }}
        label={label}
        hideLabel
        clearable={false}
        min={min}
        max={max}
        today={today}
        value={value}
        onChange={(next) => {
          if (next !== value && next >= min && next <= max) onChange(next);
        }}
      />
      <Button
        type="button"
        variant="ghost"
        size="sm"
        className="px-2!"
        aria-label={month ? '下个月' : '后一天'}
        disabled={value >= max}
        onClick={() => onChange(shift(value, 1))}
      >
        <ChevronRight size={16} aria-hidden="true" />
      </Button>
    </div>
  );
}
