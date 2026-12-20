"use client";

import { useId, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import type { KeyboardEvent, ReactNode } from "react";
import { ChevronDown, ChevronLeft, ChevronRight } from "lucide-react";
import { animate, motion, useMotionValue, useMotionValueEvent, useReducedMotion, useTransform } from "motion/react";
import type { MotionValue } from "motion/react";
import { motionTokens } from "../lib/motion-tokens";
import { useToday } from "../lib/use-today";
import styles from "./calendar.module.css";

export type CalendarDateMatcher = (date: Date) => boolean;
export type CalendarPrecision = "year" | "month" | "day";

export interface CalendarProps {
  precision?: CalendarPrecision;
  value?: Date;
  onChange?: (date: Date) => void;
  month?: Date;
  onMonthChange?: (month: Date) => void;
  minDate?: Date;
  maxDate?: Date;
  /** Override the viewer's local day for calendars in another time zone. */
  today?: Date;
  disabledDates?: CalendarDateMatcher;
  locale?: string;
  className?: string;
  /** Adds a Today button that slides back to the current month and selects today when it is available. */
  showToday?: boolean;
}

const startOfDay = (date: Date) => new Date(date.getFullYear(), date.getMonth(), date.getDate());
const monthStart = (date: Date) => new Date(date.getFullYear(), date.getMonth(), 1);
const sameDay = (a?: Date, b?: Date) => Boolean(a && b && a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate());
const sameMonth = (a?: Date, b?: Date) => Boolean(a && b && a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth());
const addDays = (date: Date, amount: number) => new Date(date.getFullYear(), date.getMonth(), date.getDate() + amount);
const addMonths = (date: Date, amount: number) => new Date(date.getFullYear(), date.getMonth() + amount, 1);
/** Moves by whole months and keeps the day, clamped to the shorter month: January 31 plus one month is February 28. */
const shiftMonths = (date: Date, amount: number) => new Date(date.getFullYear(), date.getMonth() + amount, Math.min(date.getDate(), new Date(date.getFullYear(), date.getMonth() + amount + 1, 0).getDate()));
const isBefore = (a: Date, b?: Date) => Boolean(b && startOfDay(a).getTime() < startOfDay(b).getTime());
const isAfter = (a: Date, b?: Date) => Boolean(b && startOfDay(a).getTime() > startOfDay(b).getTime());
const dateKey = (date: Date) => `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, "0")}-${String(date.getDate()).padStart(2, "0")}`;
/** Every month shows six weeks, so the grid keeps one height and never jumps while months change. */
const makeWeeks = (month: Date) => {
  const start = addDays(month, -month.getDay());
  return Array.from({ length: 6 }, (_, week) => Array.from({ length: 7 }, (_, day) => addDays(start, week * 7 + day)));
};

const subscribeNothing = () => () => {};
const clientSnapshot = () => true;
const serverSnapshot = () => false;
/** The viewer's local date (lib/use-today.ts, shared with date-range-picker). Re-exported so existing imports from calendar keep working. */
export { useToday } from "../lib/use-today";

/** Months sit side by side on one strip. Rapid clicks retarget the same spring, so the strip never queues or stacks panes. */
const stripSpring = { ...motionTokens.spring.smooth, restDelta: 0.002 } as const;
const monthIndex = (date: Date) => date.getFullYear() * 12 + date.getMonth();
const fromIndex = (index: number) => new Date(Math.floor(index / 12), ((index % 12) + 12) % 12, 1);

// Each page shows one month, one year or a block of twelve years.
const pageMonths = { day: 1, month: 12, year: 144 };
const pageLabels = {
  zh: { day: ["上个月", "下个月"], month: ["上一年", "下一年"], year: ["前 12 年", "后 12 年"] },
  en: { day: ["Previous month", "Next month"], month: ["Previous year", "Next year"], year: ["Previous 12 years", "Next 12 years"] },
};

/** One month on the strip. Only the month being navigated to is focusable and exposed; the one sliding past is inert. */
function MonthPane({ index, position, present, children }: { index: number; position: MotionValue<number>; present: boolean; children: ReactNode }) {
  const x = useTransform(position, (value) => `calc(${(index - value) * 100}% + ${(index - value) * 16}px)`);
  const opacity = useTransform(position, (value) => 1 - Math.min(1, Math.abs(index - value)) * 0.6);
  return <motion.div className={styles.monthBody} style={{ x, opacity }} data-present={present || undefined} aria-hidden={present ? undefined : true} inert={!present}>{children}</motion.div>;
}

export function Calendar({
  precision = "day",
  value,
  onChange,
  month: controlledMonth,
  onMonthChange,
  minDate,
  maxDate,
  today: suppliedToday,
  disabledDates,
  locale = "en-US",
  className,
  showToday = false,
}: CalendarProps) {
  const titleId = useId();
  const chinese = /^zh(?:-|$)/i.test(locale);
  const localToday = useToday();
  const today = suppliedToday ?? localToday;
  // Motion preference only counts after hydration, so server and client markup agree.
  const hydrated = useSyncExternalStore(subscribeNothing, clientSnapshot, serverSnapshot);
  const reducedMotion = (useReducedMotion() ?? false) && hydrated;
  const [internalMonth, setInternalMonth] = useState(() => (value ? monthStart(value) : undefined));
  const [view, setView] = useState<CalendarPrecision>(precision);
  const [focusedDate, setFocusedDate] = useState(value);
  const viewportRef = useRef<HTMLDivElement>(null);
  const focusRequest = useRef(false);
  // Without a value or month the calendar waits for the client's today, then settles on that month once.
  const fallback = value ?? today;
  const first = minDate ? monthIndex(minDate) : -Infinity;
  const last = maxDate ? monthIndex(maxDate) : Infinity;
  const clamp = (index: number) => Math.max(first, Math.min(last, index));
  const cursor = controlledMonth ?? internalMonth ?? fallback;
  const target = cursor ? clamp(monthIndex(cursor)) : 0;
  const month = cursor && fromIndex(target);
  if (!controlledMonth && !internalMonth && month) setInternalMonth(month);
  const monthTime = month?.getTime();
  const weeks = useMemo(() => (view === "day" && monthTime !== undefined ? makeWeeks(new Date(monthTime)) : []), [monthTime, view]);
  // The strip position is measured in months. The panes on either side of it render, plus the month being navigated to.
  const position = useMotionValue(target);
  const [span, setSpan] = useState<[number, number]>([target, target]);
  useMotionValueEvent(position, "change", (value) => {
    const next: [number, number] = [Math.floor(value + 1e-3), Math.ceil(value - 1e-3)];
    setSpan((current) => (current[0] === next[0] && current[1] === next[1] ? current : next));
  });
  const ready = month !== undefined;
  const placed = useRef(ready);
  useLayoutEffect(() => {
    if (!ready) return;
    const from = position.get();
    if (from === target) return;
    // Only animate the strip when days are visible.
    if (!placed.current || reducedMotion || view !== "day") { placed.current = true; position.jump(target); return; }
    // Long jumps (Today, a year with Shift) start one month away, so the strip never scrolls through the months between.
    if (Math.abs(target - from) > 2) position.jump(target - Math.sign(target - from));
    const controls = animate(position, target, stripSpring);
    return () => controls.stop();
  }, [ready, target, reducedMotion, position, view]);
  const paneIndexes = Array.from(new Set([span[0], span[1], target])).sort((a, b) => a - b);
  const formatter = useMemo(() => new Intl.DateTimeFormat(locale, { month: "long", year: "numeric" }), [locale]);
  const shortMonth = useMemo(() => new Intl.DateTimeFormat(locale, { month: "short" }), [locale]);
  const weekdayFormatter = useMemo(() => new Intl.DateTimeFormat(locale, { weekday: "short" }), [locale]);
  const weekdays = useMemo(() => Array.from({ length: 7 }, (_, index) => weekdayFormatter.format(new Date(2024, 0, 7 + index))), [weekdayFormatter]);
  const monthLabel = month ? formatter.format(month) : "";
  const isDisabled = (date: Date) => isBefore(date, minDate) || isAfter(date, maxDate) || Boolean(disabledDates?.(date));
  const pageSize = pageMonths[view];
  const pageStart = target - target % pageSize;
  const previousDisabled = pageStart <= first;
  const nextDisabled = pageStart + pageSize > last;
  const [previousLabel, nextLabel] = pageLabels[chinese ? "zh" : "en"][view];
  const yearLabel = month?.toLocaleDateString(locale, { year: "numeric" });
  const pageLabel = view === "day" ? monthLabel : view === "month" ? yearLabel : `${pageStart / 12} – ${pageStart / 12 + 11}`;
  const todaySelectable = Boolean(today && !isDisabled(today) && onChange);
  const todayIdle = Boolean(today && sameMonth(month, today) && (!todaySelectable || sameDay(value, today)));
  // Roving tab stop: the day last focused, else the selection, else today, else the first open day of the month.
  const tabbableKey = (() => {
    const open = (date?: Date) => (date && sameMonth(date, month) && !isDisabled(date) ? dateKey(date) : "");
    return open(focusedDate) || open(value) || open(today) || dateKey(weeks.flat().find((date) => sameMonth(date, month) && !isDisabled(date)) ?? new Date(0));
  })();

  const changeMonth = (target: Date) => {
    const normalized = fromIndex(clamp(monthIndex(target)));
    if (!controlledMonth) setInternalMonth(normalized);
    onMonthChange?.(normalized);
  };

  /** Focus follows the single tab stop across pages and changes of precision. */
  useLayoutEffect(() => {
    if (!focusRequest.current) return;
    focusRequest.current = false;
    viewportRef.current?.querySelector<HTMLButtonElement>('[data-present] [tabindex="0"]')?.focus();
  });

  const showView = (next: CalendarPrecision) => {
    focusRequest.current = true;
    setView(next);
  };

  /** Clamps a keyboard move to the allowed range and steps past blocked days in the direction of travel. */
  const moveFocus = (from: Date, target: Date, step: number) => {
    let next = isBefore(target, minDate) && minDate ? startOfDay(minDate) : isAfter(target, maxDate) && maxDate ? startOfDay(maxDate) : target;
    for (let tries = 0; tries < 42 && isDisabled(next); tries += 1) next = addDays(next, step);
    if (isDisabled(next) || sameDay(next, from)) return;
    setFocusedDate(next);
    focusRequest.current = true;
    if (!sameMonth(next, month)) changeMonth(next);
  };

  const onDayKeyDown = (event: KeyboardEvent<HTMLButtonElement>, date: Date) => {
    if (event.key === "Enter" || event.key === " ") {
      event.preventDefault();
      if (!isDisabled(date)) onChange?.(date);
      return;
    }
    const moves: Record<string, [Date, number]> = {
      ArrowLeft: [addDays(date, -1), -1],
      ArrowRight: [addDays(date, 1), 1],
      ArrowUp: [addDays(date, -7), -1],
      ArrowDown: [addDays(date, 7), 1],
      Home: [addDays(date, -date.getDay()), 1],
      End: [addDays(date, 6 - date.getDay()), -1],
      PageUp: [shiftMonths(date, event.shiftKey ? -12 : -1), -1],
      PageDown: [shiftMonths(date, event.shiftKey ? 12 : 1), 1],
    };
    const move = moves[event.key];
    if (!move) return;
    event.preventDefault();
    moveFocus(date, move[0], move[1]);
  };

  const goToToday = () => {
    if (!today || !month || todayIdle) return;
    setFocusedDate(today);
    if (!sameMonth(today, month)) changeMonth(today);
    if (todaySelectable && !sameDay(value, today)) onChange?.(today);
  };

  const cx = (...names: (string | false | undefined)[]) => names.filter(Boolean).join(" ");

  // Browsing the year/month pages only moves the cursor. Commit at the field's precision.
  const periodSize = view === "year" ? 12 : 1;
  const choosePeriod = (index: number) => {
    if (view === precision) return onChange?.(fromIndex(index));
    changeMonth(fromIndex(index + target % periodSize));
    if (view === "month" && focusedDate) {
      setFocusedDate(shiftMonths(focusedDate, index - monthIndex(focusedDate)));
    }
    showView(view === "year" ? "month" : "day");
  };

  const onPeriodKeyDown = (event: KeyboardEvent<HTMLButtonElement>, column: number) => {
    const offsets: Record<string, number> = {
      ArrowLeft: -1, ArrowRight: 1, ArrowUp: -3, ArrowDown: 3,
      Home: -column, End: 2 - column, PageUp: -12, PageDown: 12,
    };
    const offset = offsets[event.key];
    if (offset === undefined) return;
    event.preventDefault();
    const next = clamp(target + offset * periodSize);
    if (next === target) return;
    focusRequest.current = true;
    changeMonth(fromIndex(next));
  };

  const renderPeriods = () => (
    <div role="grid" aria-label={pageLabel} data-present className={cx("grid grid-rows-4 gap-2", precision === "day" && "absolute inset-0")}>
      {Array.from({ length: 4 }, (_, row) => (
        <div key={row} role="row" className="grid grid-cols-3 gap-2">
          {Array.from({ length: 3 }, (_, column) => {
            const index = pageStart + (row * 3 + column) * periodSize;
            const contains = (at: number) => at >= index && at < index + periodSize;
            const selected = !!value && contains(monthIndex(value));
            const date = fromIndex(index);
            return <button
              key={index}
              type="button"
              role="gridcell"
              aria-selected={selected}
              tabIndex={contains(target) ? 0 : -1}
              disabled={index > last || index + periodSize <= first}
              className={cx(
                "min-h-(--control-height-md) rounded-(--radius-control) text-(length:--text-sm) font-medium tabular-nums",
                "disabled:cursor-default disabled:font-normal disabled:text-[color-mix(in_oklab,var(--text-muted)_90%,var(--text-secondary))]",
                selected ? "bg-(--accent-strong) text-surface-raised" : "enabled:hover:bg-surface-muted",
              )}
              onKeyDown={(event) => onPeriodKeyDown(event, column)}
              onClick={() => choosePeriod(index)}
            >
              {view === "year" ? date.getFullYear() : shortMonth.format(date)}
            </button>;
          })}
        </div>
      ))}
    </div>
  );

  const renderMonth = (paneMonth: Date, present: boolean) => (
    <div className={styles.grid} role="grid" aria-label={formatter.format(paneMonth)}>
      {makeWeeks(paneMonth).map((week) => <div key={week[0]?.getTime()} className={styles.week} role="row">
        {week.map((date) => {
          const key = dateKey(date);
          return <button
            key={key}
            type="button"
            role="gridcell"
            data-date={key}
            aria-label={date.toLocaleDateString(locale, { dateStyle: "full" })}
            aria-selected={sameDay(date, value)}
            aria-current={sameDay(date, today) ? "date" : undefined}
            tabIndex={present && key === tabbableKey ? 0 : -1}
            disabled={isDisabled(date)}
            className={cx(styles.day, !sameMonth(date, paneMonth) && styles.outside)}
            onFocus={() => setFocusedDate(date)}
            onKeyDown={(event) => onDayKeyDown(event, date)}
            onClick={() => onChange?.(date)}
          ><span className={styles.dayNumber}>{date.getDate()}</span></button>;
        })}
      </div>)}
    </div>
  );

  const jumpClass = "inline-flex min-h-(--control-height-sm) items-center gap-1 rounded-(--radius-control) px-1 font-medium tabular-nums hover:bg-surface-muted";
  return <section className={cx(styles.calendar, className)} aria-labelledby={titleId}>
      <div className={cx(styles.header, "sticky top-0 z-[1] bg-surface-raised pt-3")}>
        <h2 className={cx(styles.heading, "flex min-h-(--control-height-sm) items-center gap-1 tabular-nums")}>
          {month && (view === "year" ? pageLabel : <>
            <button type="button" className={jumpClass} aria-label={chinese ? `选择年份，${yearLabel}` : `Choose year, ${yearLabel}`} onClick={() => showView("year")}>
              {yearLabel}<ChevronDown size={14} aria-hidden="true" />
            </button>
            {view === "day" && <button type="button" className={jumpClass} aria-label={chinese ? `选择月份，${month.getMonth() + 1}月` : `Choose month, ${monthLabel}`} onClick={() => showView("month")}>
              {shortMonth.format(month)}<ChevronDown size={14} aria-hidden="true" />
            </button>}
          </>)}
        </h2>
        <span className={styles.srOnly} id={titleId} aria-live="polite">{month && pageLabel}</span>
        <div className={styles.navigation}>
          {showToday && view === "day" && <button type="button" className={styles.todayButton} aria-disabled={todayIdle || undefined} aria-label={today ? `Today, ${today.toLocaleDateString(locale, { dateStyle: "full" })}` : "Today"} onClick={goToToday}>Today</button>}
          <button type="button" className={styles.navButton} aria-label={previousLabel} aria-disabled={previousDisabled || undefined} onClick={() => { if (!previousDisabled && month) changeMonth(addMonths(month, -pageSize)); }}>
            <ChevronLeft size={16} strokeWidth={1.75} aria-hidden="true" />
          </button>
          <button type="button" className={styles.navButton} aria-label={nextLabel} aria-disabled={nextDisabled || undefined} onClick={() => { if (!nextDisabled && month) changeMonth(addMonths(month, pageSize)); }}>
            <ChevronRight size={16} strokeWidth={1.75} aria-hidden="true" />
          </button>
        </div>
      </div>
      <div ref={viewportRef} className="relative">
        {precision === "day" && <>
          <div className={cx(styles.weekdays, view !== "day" && "invisible")} aria-hidden="true">{weekdays.map((day, index) => <span key={`${day}-${index}`}>{day.slice(0, 2)}</span>)}</div>
          <div className={styles.monthViewport}>
            {month && view === "day" ? paneIndexes.map((index) => <MonthPane key={index} index={index} position={position} present={index === target}>{renderMonth(fromIndex(index), index === target)}</MonthPane>)
              : <div className={styles.monthBody} aria-hidden="true"><div className={styles.grid}>{Array.from({ length: 6 }, (_, week) => <div key={week} className={styles.week}>{Array.from({ length: 7 }, (_, day) => <span key={day} className={styles.placeholderDay} />)}</div>)}</div></div>}
          </div>
        </>}
        {month && view !== "day" && renderPeriods()}
      </div>
    </section>;
}

export { addDays, addMonths, sameDay, startOfDay };
