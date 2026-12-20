import { useEffect, useId, useRef, useState } from 'react';
import type { CalendarPrecision } from '@/components/arc/calendar/calendar';
import { DatePicker } from '@/components/arc/date-picker/date-picker';
import { Input } from '@/components/arc/input/input';
import { Select } from '@/components/arc/select/select';
import { TimePicker } from '@/components/arc/time-picker/time-picker';
import { localDate } from '@/utils/node-assets';

interface FieldProps {
  label: string;
  value: string;
  onChange: (value: string) => void;
  placeholder?: string;
  disabled?: boolean;
  className?: string;
}

interface DateFieldProps extends FieldProps {
  /** Values and bounds use YYYY, YYYY-MM or YYYY-MM-DD at the chosen precision. */
  precision?: CalendarPrecision;
  min?: string;
  max?: string;
  today?: string;
  format?: Pick<Intl.DateTimeFormatOptions, 'year' | 'month' | 'day'>;
  hideLabel?: boolean;
  clearable?: boolean;
}

const dateParts = {
  year: { suffix: '-01-01', placeholder: '请选择年份' },
  month: { suffix: '-01', placeholder: '请选择月份' },
  day: { suffix: '', placeholder: '请选择日期' },
};

export function DateField({
  value,
  onChange,
  precision = 'day',
  min,
  max,
  today,
  ...props
}: DateFieldProps) {
  // Parse at local noon so the civil date never shifts with the browser's UTC offset.
  const { suffix, placeholder } = dateParts[precision];
  const parse = (part?: string) => (part ? new Date(`${part}${suffix}T12:00`) : undefined);
  return (
    <DatePicker
      placeholder={placeholder}
      {...props}
      locale="zh-CN"
      precision={precision}
      minDate={parse(min)}
      maxDate={parse(max)}
      today={parse(today)}
      value={parse(value)}
      onChange={(day) => onChange(day ? localDate(day).slice(0, 10 - suffix.length) : '')}
    />
  );
}

export function TimeField({ placeholder = '请选择时间', ...props }: FieldProps) {
  return <TimePicker {...props} placeholder={placeholder} format="24h" minuteStep={1} />;
}

const commonTimeZones = [
  'UTC',
  'Asia/Shanghai',
  'Asia/Hong_Kong',
  'Asia/Taipei',
  'Asia/Singapore',
  'Asia/Tokyo',
  'Europe/London',
  'Europe/Berlin',
  'America/New_York',
  'America/Los_Angeles',
];
const customZone = 'custom';
const timeZoneOptions = [
  { value: customZone, label: '自定义时区' },
  ...commonTimeZones.map((zone) => ({ value: zone, label: zone })),
];

function revealTimeZoneInput(field: HTMLInputElement) {
  // Keep the dialog header fixed, and leave room for the node page's sticky save bar.
  field.scrollIntoView({ block: field.closest('[role="dialog"]') ? 'nearest' : 'center' });
}

export function TimeZoneField({
  label,
  value,
  onChange,
  disabled,
  className = '',
  description,
}: Omit<FieldProps, 'placeholder'> & { description?: string }) {
  const id = useId();
  const hintId = description ? id : undefined;
  const input = useRef<HTMLInputElement>(null);
  const focusInput = useRef(false);
  // Keep the input mounted if the user types a preset, but respect external form resets.
  const [typedValue, setTypedValue] = useState<string>();
  const custom = value === typedValue || (value !== '' && !commonTimeZones.includes(value));

  // Dialogs scroll independently when rotation or the on-screen keyboard changes the layout.
  useEffect(() => {
    const field = input.current;
    if (!custom || !field) return;
    const viewport = window.visualViewport ?? window;
    const reveal = () => {
      if (field === document.activeElement && (window.visualViewport?.scale ?? 1) === 1)
        revealTimeZoneInput(field);
    };
    viewport.addEventListener('resize', reveal);
    return () => viewport.removeEventListener('resize', reveal);
  }, [custom]);

  function typeZone(next: string) {
    setTypedValue(next);
    onChange(next);
  }

  return (
    <div className={`grid min-w-0 content-start gap-2 text-text-secondary ${className}`}>
      <Select
        label={label}
        disabled={disabled}
        value={custom ? customZone : value}
        options={timeZoneOptions}
        placeholder="请选择时区"
        aria-describedby={hintId}
        className="min-w-0 border-text-muted!"
        onValueChange={(next) => {
          focusInput.current = next === customZone;
          if (next === customZone) return typeZone('');
          setTypedValue(undefined);
          onChange(next);
        }}
        onCloseAutoFocus={(event) => {
          if (!focusInput.current) return;
          focusInput.current = false;
          if (!input.current || input.current.disabled) return;
          event.preventDefault();
          input.current.focus({ preventScroll: true });
          revealTimeZoneInput(input.current);
        }}
      />
      {custom && (
        <Input
          ref={input}
          label="自定义 IANA 时区"
          hideLabel
          required
          disabled={disabled}
          value={value}
          onChange={(event) => typeZone(event.target.value)}
          placeholder="例如 Asia/Bangkok"
          aria-describedby={hintId}
          autoCapitalize="none"
          autoComplete="off"
          spellCheck={false}
          className="min-w-0 scroll-my-2 border-text-muted! placeholder:text-text-secondary! focus:border-(--accent-strong)!"
        />
      )}
      {description && (
        <span id={hintId} className="text-(length:--text-xs)">
          {description}
        </span>
      )}
    </div>
  );
}
