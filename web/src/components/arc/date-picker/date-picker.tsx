"use client";

import { useEffect, useId, useRef, useState } from "react";
import type { ButtonHTMLAttributes, KeyboardEvent } from "react";
import { AnimatePresence, motion, useReducedMotion } from "motion/react";
import type { Variants } from "motion/react";
import { CalendarDays, ChevronDown } from "lucide-react";
import { Calendar, type CalendarDateMatcher, type CalendarPrecision } from "../calendar/calendar";
import { motionTokens } from "../lib/motion-tokens";
import { Popover, PopoverContent, PopoverTrigger } from "../popover/popover";
import styles from "./date-picker.module.css";

export interface DatePickerProps extends Omit<ButtonHTMLAttributes<HTMLButtonElement>, "value" | "onChange"> {
  label: string;
  hideLabel?: boolean;
  clearable?: boolean;
  precision?: CalendarPrecision;
  value?: Date;
  onChange?: (date: Date | undefined) => void;
  description?: string;
  placeholder?: string;
  minDate?: Date;
  maxDate?: Date;
  today?: Date;
  disabledDates?: CalendarDateMatcher;
  locale?: string;
  format?: Intl.DateTimeFormatOptions;
  /** Adds a Today button to the calendar header. */
  showToday?: boolean;
}

const monthStart = (date: Date) => new Date(date.getFullYear(), date.getMonth(), 1);
const { duration, ease, blur } = motionTokens;
const instant = { duration: duration.instant };
/** Each part of the date rolls with time: a later date rises from below, an earlier one drops from above. Parts that did not change stay still. */
const valueRoll: Variants = {
  enter: (direction: number) => ({ opacity: 0, y: `${direction * 0.35}em`, filter: `blur(${blur.soft}px)` }),
  center: { opacity: 1, y: 0, filter: "blur(0px)", transition: { duration: duration.standard, ease: ease.enter } },
  exit: (direction: number) => ({ opacity: 0, y: `${direction * -0.3}em`, filter: `blur(${blur.subtle}px)`, transition: { duration: motionTokens.duration.fast, ease: ease.standard } }),
};
/** Reduced motion keeps a short crossfade; resting values match the roll so server and client markup agree. */
const valueFade: Variants = { enter: { opacity: 0 }, center: { opacity: 1, y: 0, filter: "blur(0px)", transition: instant }, exit: { opacity: 0, transition: instant } };
/** The footer confirms the pick: new copy rises in with a soft blur while the old line lifts away. */
const statusRise: Variants = {
  enter: { opacity: 0, y: "0.3em", filter: `blur(${blur.soft}px)` },
  center: { opacity: 1, y: 0, filter: "blur(0px)", transition: { duration: duration.standard, ease: ease.enter } },
  exit: { opacity: 0, y: "-0.3em", filter: `blur(${blur.subtle}px)`, transition: { duration: motionTokens.duration.fast, ease: ease.standard } },
};

const formats = {
  year: { year: "numeric" },
  month: { year: "numeric", month: "short" },
  day: { year: "numeric", month: "short", day: "numeric" },
} satisfies Record<CalendarPrecision, Intl.DateTimeFormatOptions>;

export function DatePicker({
  label, hideLabel, clearable = true, precision = "day", value, onChange, description,
  placeholder = "Select a date", minDate, maxDate, today, disabledDates, locale = "en-US",
  format = formats[precision], showToday, id, className, disabled, ...buttonProps
}: DatePickerProps) {
  const chinese = /^zh(?:-|$)/i.test(locale);
  const unit = { year: "年份", month: "月份", day: "日期" }[precision];
  const generatedId = useId();
  const controlId = id ?? generatedId;
  const hintId = description ? `${controlId}-description` : undefined;
  const [open, setOpen] = useState(false);
  const [month, setMonth] = useState<Date>();
  const popoverRef = useRef<HTMLDivElement>(null);
  const closeTimer = useRef<number | undefined>(undefined);
  const formatter = new Intl.DateTimeFormat(locale, format);
  const reduce = useReducedMotion() ?? false;
  const time = value?.getTime() ?? null;
  const [previousTime, setPreviousTime] = useState(time);
  const [direction, setDirection] = useState(1);
  if (previousTime !== time) { setPreviousTime(time); setDirection(time === null || previousTime === null || time >= previousTime ? 1 : -1); }
  const shown = value ? formatter.format(value) : placeholder;
  const parts = value ? formatter.formatToParts(value) : [];
  // Parts after a wider or narrower segment move on the same curve the new text arrives on, so they never overlap it.
  const partMotion = reduce ? { duration: 0 } : { duration: duration.standard, ease: ease.enter };

  useEffect(() => () => window.clearTimeout(closeTimer.current), []);

  const changeOpen = (next: boolean) => {
    window.clearTimeout(closeTimer.current);
    if (next) setMonth(monthStart(value ?? today ?? new Date()));
    setOpen(next);
  };
  /** Let the footer confirm the pick before returning focus to the field. */
  const selectDate = (date: Date | undefined) => {
    onChange?.(date);
    window.clearTimeout(closeTimer.current);
    if (reduce || !date || !clearable) setOpen(false);
    else closeTimer.current = window.setTimeout(() => setOpen(false), duration.standard * 1000);
  };
  const onTriggerKeyDown = (event: KeyboardEvent<HTMLButtonElement>) => {
    buttonProps.onKeyDown?.(event);
    if (!event.defaultPrevented && event.key === "ArrowDown" && !open) {
      event.preventDefault();
      changeOpen(true);
    }
  };

  return <div className={[styles.field, className].filter(Boolean).join(" ")}>
    <label className={hideLabel ? styles.srOnly : styles.label} htmlFor={controlId}>{label}</label>
    <Popover open={open} onOpenChange={changeOpen}>
      <PopoverTrigger {...buttonProps} id={controlId} type="button" disabled={disabled} aria-describedby={[`${controlId}-value`, hintId, buttonProps["aria-describedby"]].filter(Boolean).join(" ")} className={styles.trigger} onKeyDown={onTriggerKeyDown}>
        <CalendarDays size={16} strokeWidth={1.75} aria-hidden="true" />
        <span id={`${controlId}-value`} className={styles.srOnly}>{shown}</span>
        <span className={styles.valueText} aria-hidden="true">
          <AnimatePresence mode="popLayout" initial={false} custom={1}>
            {value ? <motion.span key="value" className={styles.value} custom={1} variants={reduce ? valueFade : valueRoll} initial="enter" animate="center" exit="exit">
              {parts.map((part, index) => <motion.span key={`${index}-${part.type}`} className={styles.part} layout="position" layoutDependency={time} transition={partMotion}>
                {part.type === "literal" ? <span className={styles.partValue}>{part.value}</span> : <AnimatePresence mode="popLayout" initial={false} custom={direction}><motion.span key={part.value} className={styles.partValue} custom={direction} variants={reduce ? valueFade : valueRoll} initial="enter" animate="center" exit="exit">{part.value}</motion.span></AnimatePresence>}
              </motion.span>)}
            </motion.span> : <motion.span key="placeholder" className={styles.placeholder} custom={-1} variants={reduce ? valueFade : valueRoll} initial="enter" animate="center" exit="exit">{placeholder}</motion.span>}
          </AnimatePresence>
        </span>
        <ChevronDown className={styles.chevron} size={16} strokeWidth={1.75} aria-hidden="true" />
      </PopoverTrigger>
      <PopoverContent
        ref={popoverRef}
        className="w-80 scroll-pt-16 pt-0! pb-3! [@media(height<56rem)]:w-74"
        align={precision === "day" ? "start" : "center"}
        sideOffset={8}
        aria-label={chinese ? `${label}日历` : `${label} calendar`}
        onOpenAutoFocus={(event) => {
          const cell = popoverRef.current?.querySelector<HTMLButtonElement>('[data-present] [role="gridcell"][tabindex="0"]');
          if (cell) {
            event.preventDefault();
            // Wait for the popover's available height before scrolling the focused cell into view.
            requestAnimationFrame(() => {
              if (popoverRef.current?.dataset.state === "open") cell.focus();
            });
          }
        }}
      >
        <Calendar precision={precision} value={value} onChange={selectDate} month={month} onMonthChange={setMonth} minDate={minDate} maxDate={maxDate} today={today} disabledDates={disabledDates} locale={locale} showToday={showToday} />
        {clearable && <div className={styles.footer}>
          <button type="button" onClick={() => selectDate(undefined)} disabled={!value}>{chinese ? `清除${unit}` : "Clear"}</button>
          <span className={styles.status}>
            <AnimatePresence initial={false}>
              <motion.span key={time ?? "none"} variants={reduce ? valueFade : statusRise} initial="enter" animate="center" exit="exit">
                {value ? shown : chinese ? `请选择${unit}` : `Choose a ${precision}`}
              </motion.span>
            </AnimatePresence>
          </span>
        </div>}
      </PopoverContent>
    </Popover>
    {description && <span id={hintId} className={styles.description}>{description}</span>}
  </div>;
}
