'use client';

import { ChevronDown, Clock3 } from 'lucide-react';
import type { Variants } from 'motion/react';
import { AnimatePresence, motion, useReducedMotion } from 'motion/react';
import { useId, useLayoutEffect, useRef, useState } from 'react';
import { Button } from '../button/button';
import field from '../date-picker/date-picker.module.css';
import { motionTokens } from '../lib/motion-tokens';
import { Popover, PopoverContent, PopoverTrigger } from '../popover/popover';
import styles from './time-picker.module.css';

export interface TimePickerProps {
  label: string;
  value?: string;
  defaultValue?: string;
  onChange?: (value: string) => void;
  description?: string;
  placeholder?: string;
  minuteStep?: 1 | 5 | 10 | 15 | 30;
  format?: '12h' | '24h';
  disabled?: boolean;
  className?: string;
}

const pad = (value: number) => String(value).padStart(2, '0');
const toMinutes = (value: string) => {
  const [h = NaN, m = NaN] = value.split(':').map(Number);
  return Number.isFinite(h) && Number.isFinite(m) ? h * 60 + m : 0;
};
const enter = motionTokens.ease.enter;
const standard = motionTokens.ease.standard;
/** The shown time rolls like a clock face: a later time rises from below, an earlier one drops from above. */
const valueRoll: Variants = {
  enter: (direction: number) => ({
    opacity: 0,
    y: `${direction * 0.35}em`,
    filter: `blur(${motionTokens.blur.soft}px)`,
  }),
  center: {
    opacity: 1,
    y: 0,
    filter: 'blur(0px)',
    transition: { duration: motionTokens.duration.standard, ease: enter },
  },
  exit: (direction: number) => ({
    opacity: 0,
    y: `${direction * -0.3}em`,
    filter: `blur(${motionTokens.blur.subtle}px)`,
    transition: { duration: motionTokens.duration.fast, ease: standard },
  }),
};
/** Reduced motion keeps a short crossfade; the resting state matches valueRoll so server and client markup agree. */
const valueFade: Variants = {
  enter: { opacity: 0 },
  center: {
    opacity: 1,
    y: 0,
    filter: 'blur(0px)',
    transition: { duration: motionTokens.duration.instant },
  },
  exit: { opacity: 0, transition: { duration: motionTokens.duration.instant } },
};

// Separate lists keep minute-level selection to 24 + 60 options even on small screens.
function TimeColumn({
  label,
  value,
  count,
  step = 1,
  onChange,
  twelveHour,
}: {
  label: string;
  value: number;
  count: number;
  step?: number;
  onChange: (value: number) => void;
  twelveHour?: boolean;
}) {
  const id = useId();
  const selectedRef = useRef<HTMLButtonElement>(null);
  useLayoutEffect(() => {
    const option = selectedRef.current;
    const menu = option?.parentElement;
    if (!option || !menu) return;
    const reveal = () => {
      const top = option.offsetTop;
      if (top < menu.scrollTop || top + option.offsetHeight > menu.scrollTop + menu.clientHeight) {
        menu.scrollTop = top - (menu.clientHeight - option.offsetHeight) / 2;
      }
    };
    reveal();
    // Popover measures available height after mount and again on rotation.
    const observer = new ResizeObserver(reveal);
    observer.observe(menu);
    return () => observer.disconnect();
  }, [value]);

  return (
    <div className="min-w-0">
      <div id={id} className="mb-2 text-center text-(length:--text-xs) text-text-secondary">
        {label}
      </div>
      <div
        role="listbox"
        aria-labelledby={id}
        aria-activedescendant={`${id}-${value}`}
        className={styles.menu}
        tabIndex={0}
        onKeyDown={(event) => {
          const last = count - step;
          switch (event.key) {
            case 'ArrowUp':
              onChange(value <= 0 ? last : value - step);
              break;
            case 'ArrowDown':
              onChange(value >= last ? 0 : value + step);
              break;
            case 'Home':
              onChange(0);
              break;
            case 'End':
              onChange(last);
              break;
            default:
              return;
          }
          event.preventDefault();
        }}
      >
        {Array.from({ length: count / step }, (_, index) => {
          const option = index * step;
          const selected = option === value;
          return (
            <button
              key={option}
              ref={selected ? selectedRef : undefined}
              id={`${id}-${option}`}
              type="button"
              role="option"
              tabIndex={-1}
              aria-selected={selected}
              className={styles.option}
              onClick={(event) => {
                event.currentTarget.parentElement?.focus({ preventScroll: true });
                onChange(option);
              }}
            >
              {twelveHour ? `${option % 12 || 12} ${option < 12 ? 'AM' : 'PM'}` : pad(option)}
            </button>
          );
        })}
      </div>
    </div>
  );
}

export function TimePicker({
  label,
  value,
  defaultValue = '09:00',
  onChange,
  description,
  placeholder = '请选择时间',
  minuteStep = 15,
  format = '12h',
  disabled = false,
  className,
}: TimePickerProps) {
  const id = useId();
  const hintId = description ? `${id}-description` : undefined;
  const [internal, setInternal] = useState(defaultValue);
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState(0);
  const selected = value ?? internal;
  const reduce = useReducedMotion();
  const [previous, setPrevious] = useState(selected);
  const [direction, setDirection] = useState(1);
  if (previous !== selected) {
    setPrevious(selected);
    setDirection(toMinutes(selected) >= toMinutes(previous) ? 1 : -1);
  }
  const display = (raw: string) => {
    const minutes = toMinutes(raw);
    const hour = Math.floor(minutes / 60);
    const minute = minutes % 60;
    return format === '24h'
      ? `${pad(hour)}:${pad(minute)}`
      : `${hour % 12 || 12}:${pad(minute)} ${hour < 12 ? 'AM' : 'PM'}`;
  };
  const hour = Math.floor(draft / 60);
  const minute = draft % 60;
  const next = `${pad(hour)}:${pad(minute)}`;
  const changeOpen = (open: boolean) => {
    if (open) setDraft(toMinutes(selected));
    setOpen(open);
  };
  const choose = () => {
    if (disabled) return;
    if (value === undefined) setInternal(next);
    onChange?.(next);
    setOpen(false);
  };
  return (
    <div className={[field.field, className].filter(Boolean).join(' ')}>
      <label htmlFor={id} className={field.label}>
        {label}
      </label>
      <Popover open={open && !disabled} onOpenChange={changeOpen}>
        <PopoverTrigger
          id={id}
          type="button"
          className={field.trigger}
          disabled={disabled}
          aria-describedby={[`${id}-value`, hintId].filter(Boolean).join(' ')}
          onKeyDown={(event) => {
            if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
              event.preventDefault();
              changeOpen(true);
            }
          }}
        >
          <Clock3 size={16} strokeWidth={1.75} aria-hidden="true" />
          <span id={`${id}-value`} className={field.srOnly}>
            {selected ? display(selected) : placeholder}
          </span>
          <span className={styles.valueText} aria-hidden="true">
            <AnimatePresence initial={false} custom={direction}>
              <motion.span
                key={selected || 'placeholder'}
                className={selected ? field.value : field.placeholder}
                custom={direction}
                variants={reduce ? valueFade : valueRoll}
                initial="enter"
                animate="center"
                exit="exit"
              >
                {selected ? display(selected) : placeholder}
              </motion.span>
            </AnimatePresence>
          </span>
          <ChevronDown className={field.chevron} size={16} strokeWidth={1.75} aria-hidden="true" />
        </PopoverTrigger>
        <PopoverContent aria-label={label} className="w-60" sideOffset={8}>
          <div
            className="grid grid-cols-2 gap-3"
            onKeyDown={(event) => {
              if (event.key === 'Enter' || event.key === ' ') {
                event.preventDefault();
                choose();
              }
            }}
          >
            <TimeColumn
              label="小时"
              value={hour}
              count={24}
              twelveHour={format === '12h'}
              onChange={(value) => setDraft(value * 60 + minute)}
            />
            <TimeColumn
              label="分钟"
              value={minute}
              count={60}
              step={minuteStep}
              onChange={(value) => setDraft(hour * 60 + value)}
            />
          </div>
          <div className="mt-3 flex items-center justify-between gap-2 border-t border-border-subtle pt-3">
            <span className="text-(length:--text-sm) tabular-nums">{display(next)}</span>
            <Button type="button" size="sm" onClick={choose}>
              确定时间
            </Button>
          </div>
        </PopoverContent>
      </Popover>
      {description && (
        <span id={hintId} className={field.description}>
          {description}
        </span>
      )}
    </div>
  );
}
