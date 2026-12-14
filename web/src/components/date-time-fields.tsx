import { DatePicker } from '@/components/arc/date-picker/date-picker';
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

// Calendar days are independent of the time zone used when the form is saved.
export function DateField({ value, onChange, placeholder = '请选择日期', ...props }: FieldProps) {
  return (
    <DatePicker
      {...props}
      locale="zh-CN"
      placeholder={placeholder}
      value={value ? new Date(`${value}T12:00`) : undefined}
      onChange={(day) => onChange(day ? localDate(day) : '')}
    />
  );
}

export function TimeField({ placeholder = '请选择时间', ...props }: FieldProps) {
  return <TimePicker {...props} placeholder={placeholder} format="24h" minuteStep={1} />;
}
