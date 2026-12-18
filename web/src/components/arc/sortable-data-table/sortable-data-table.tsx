"use client";

import { useLayoutEffect, useMemo, useRef, useState } from "react";
import type { CSSProperties, FocusEvent, KeyboardEvent, MouseEvent as ReactMouseEvent, ReactNode, RefObject } from "react";
import { ArrowUp } from "lucide-react";
import { AnimatePresence, animate, motion, useMotionValue, useReducedMotion, type Transition, type Variants } from "motion/react";
import { motionTokens } from "../lib/motion-tokens";
import skeletonStyles from "../skeleton/skeleton.module.css";
import styles from "./sortable-data-table.module.css";

export type SortDirection = "asc" | "desc";
export type SortState = { key: string; direction: SortDirection };
export type DataColumnMobileRole =
  | "title"
  | "subtitle"
  | "status"
  | "meta"
  | "wide"
  | "actions";
export type DataTableMobileMode = "scroll" | "card";

export type DataColumn<T> = {
  key: string;
  label: string;
  sortable?: boolean;
  render?: (value: unknown, row: T) => ReactNode;
  /** Right-aligns the column with tabular numerals. Detected when every value is a number. */
  numeric?: boolean;
  /** Fixed width such as 120 or "20%". Other columns are measured once and held, so sorting never reflows them. */
  width?: number | string;
  /** Viorka: semantic card slot when the table collapses below 620px. */
  mobileRole?: DataColumnMobileRole;
};

export type SortableDataTableProps<T extends Record<string, unknown>> = {
  rows: T[];
  columns: DataColumn<T>[];
  rowKey: keyof T | ((row: T) => string);
  caption?: string;
  emptyMessage?: string;
  /** Viorka: content spanning the table body when there are no rows. */
  emptyContent?: ReactNode;
  /** Viorka: mark the body busy while requesting rows, including background refresh. */
  busy?: boolean;
  /** Viorka: render placeholder rows while reading the initial result. */
  showSkeleton?: boolean;
  /** Viorka: minimum width of the desktop table, in pixels. */
  minWidth?: number;
  /** Join rows with a single divider inside the shared table surface. */
  compact?: boolean;
  /** Keep the first data column visible when the desktop table scrolls horizontally. */
  stickyFirstColumn?: boolean;
  /** Viorka: mobile layout below 620px. Defaults to "scroll" (sticky-first-column horizontal table); "card" renders structured key-value cards. */
  mobileMode?: DataTableMobileMode;
  /** Sort applied on the first render. */
  defaultSort?: SortState;
  onSortChange?: (sort: SortState) => void;
  /** Adds a checkbox column, row click selection, and a count line with a clear action. */
  selectable?: boolean;
  /** Viorka: handle whole-row click instead of toggling row selection (selection stays on checkboxes). */
  onRowClick?: (row: T) => void;
  selectedKeys?: string[];
  defaultSelectedKeys?: string[];
  onSelectionChange?: (keys: string[]) => void;
  /** Noun for the count line, as in "6 projects". */
  itemName?: { one: string; other: string };
};

const collator = new Intl.Collator("en", { numeric: true, sensitivity: "base" });
const isEmpty = (value: unknown) => value == null || value === "";
const comparable = (value: unknown) => value instanceof Date ? value.getTime() : value;
const blur = (px: number) => `blur(${px}px)`;
const enter: Transition = { duration: motionTokens.duration.standard, ease: [...motionTokens.ease.enter] };
const leave: Transition = { duration: motionTokens.duration.fast, ease: [...motionTokens.ease.standard] };
const instant: Transition = { duration: motionTokens.duration.instant };
/** Changing text rises in from the side it is moving toward and lifts away on the other. */
const rise: Variants = {
  enter: (direction: number) => ({ opacity: 0, y: `${.3 * direction}em`, filter: blur(motionTokens.blur.soft) }),
  shown: { opacity: 1, y: "0em", filter: blur(0), transition: enter },
  gone: (direction: number) => ({ opacity: 0, y: `${-.3 * direction}em`, filter: blur(motionTokens.blur.subtle), transition: leave }),
};
/** Reduced motion keeps the same properties as rise (no travel, no blur) so the server and a reduced-motion client render identical styles. */
const fade: Variants = { enter: { opacity: 0, y: "0em", filter: blur(0) }, shown: { opacity: 1, y: "0em", filter: blur(0), transition: instant }, gone: { opacity: 0, y: "0em", filter: blur(0), transition: instant } };
/** Check and dash share three points, so the header box morphs between all and some. */
const checkPath = "M4.25 9.25 L7.25 12.25 L13.75 5.75";
const dashPath = "M4.75 9 L9 9 L13.25 9";

/** Text that changes in place. The slot eases to the new width, so the words beside it never jump. */
function Swap({ value, direction, reduced, className }: { value: string; direction: number; reduced: boolean; className?: string }) {
  const inner = useRef<HTMLSpanElement>(null);
  const width = useMotionValue<number | string>("auto");
  useLayoutEffect(() => {
    const node = inner.current;
    if (!node) return;
    let settled = false;
    const measure = () => {
      const next = node.getBoundingClientRect().width;
      if (settled && !reduced) animate(width, next, motionTokens.spring.morph); else width.jump(next);
      settled = true;
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(node);
    return () => observer.disconnect();
  }, [reduced, width]);
  return <motion.span className={[styles.swap, className].filter(Boolean).join(" ")} style={{ width }}>
    <span ref={inner} className={styles.swapInner}>
      <AnimatePresence mode="popLayout" initial={false} custom={direction}>
        <motion.span key={value} className={styles.swapText} custom={direction} variants={reduced ? fade : rise} initial="enter" animate="shown" exit="gone">{value}</motion.span>
      </AnimatePresence>
    </span>
  </motion.span>;
}

/** The arrow fades in where a column becomes sorted and flips on a spring when the direction changes. */
function SortGlyph({ active, descending, reduced }: { active: boolean; descending: boolean; reduced: boolean }) {
  const rotate = useMotionValue(descending ? 180 : 0);
  const seen = useRef({ active, hiddenAt: -Infinity });
  useLayoutEffect(() => {
    const state = seen.current;
    if (active) {
      // Turn only while the arrow is visible; a freshly shown arrow starts pointing the right way.
      const visible = state.active || performance.now() - state.hiddenAt < 160;
      if (visible && !reduced) animate(rotate, descending ? 180 : 0, motionTokens.spring.snappy);
      else rotate.jump(descending ? 180 : 0);
    } else if (state.active) state.hiddenAt = performance.now();
    state.active = active;
  }, [active, descending, reduced, rotate]);
  const transition: Transition = reduced ? instant : active ? { opacity: enter, filter: enter, scale: motionTokens.spring.snappy } : { duration: motionTokens.duration.instant, ease: [...motionTokens.ease.standard] };
  return <span className={styles.sortIcon} aria-hidden="true">
    <ArrowUp className={styles.sortHint} size={16} strokeWidth={1.75} />
    <motion.span className={styles.sortArrow} style={{ rotate }} initial={false} animate={active ? { opacity: 1, scale: 1, filter: blur(0) } : { opacity: 0, scale: .6, filter: blur(motionTokens.blur.subtle) }} transition={transition}><ArrowUp size={16} strokeWidth={1.75} /></motion.span>
  </span>;
}

function SelectBox({ checked, mixed = false, disabled = false, label, nav, reduced, onToggle, inputRef }: { checked: boolean; mixed?: boolean; disabled?: boolean; label: string; nav: "head" | "row"; reduced: boolean; onToggle: (extend: boolean) => void; inputRef?: RefObject<HTMLInputElement | null> }) {
  const local = useRef<HTMLInputElement>(null);
  const ref = inputRef ?? local;
  const on = checked || mixed;
  useLayoutEffect(() => { if (ref.current) ref.current.indeterminate = mixed; }, [mixed, ref]);
  const opacity: Transition = { duration: on ? motionTokens.duration.instant : motionTokens.duration.fast, ease: [...motionTokens.ease.standard] };
  return <label className={styles.selectHit}>
    <input ref={ref} type="checkbox" className={styles.selectInput} checked={checked} disabled={disabled} aria-label={label} data-nav={disabled ? undefined : nav} onChange={event => onToggle((event.nativeEvent as MouseEvent).shiftKey === true)} />
    <span className={styles.selectBox} data-on={on || undefined} aria-hidden="true">
      <motion.span className={styles.selectFill} initial={false} animate={{ opacity: on ? 1 : 0, scale: on ? 1 : .6 }} transition={reduced ? { duration: 0 } : { scale: motionTokens.spring.snappy, opacity }} />
      <svg className={styles.selectMark} viewBox="0 0 18 18" fill="none" focusable="false">
        <motion.path initial={false} animate={{ d: mixed ? dashPath : checkPath, pathLength: on ? 1 : 0, opacity: on ? 1 : 0 }} transition={reduced ? { duration: 0 } : { d: motionTokens.spring.morph, pathLength: motionTokens.spring.snappy, opacity }} stroke="currentColor" strokeWidth={1.75} strokeLinecap="round" strokeLinejoin="round" />
      </svg>
    </span>
  </label>;
}

function SkeletonRows<T>({ columns, mobileRoles, numeric, selectable }: { columns: DataColumn<T>[]; mobileRoles: DataColumnMobileRole[]; numeric: Set<string>; selectable: boolean }) {
  return [0, 1, 2].map(row => (
    <tr key={row} data-placeholder="loading" aria-hidden="true" style={{ "--index": row } as CSSProperties}>
      {selectable && <td className={styles.selectCell}><span className={`${styles.skeletonBox} ${skeletonStyles.pulse}`} /></td>}
      {columns.map((column, index) => (
        <td key={column.key} data-primary={index === 0 || undefined} data-mobile-role={mobileRoles[index]} data-numeric={numeric.has(column.key) || undefined}>
          <span className={`${styles.skeletonLine} ${skeletonStyles.pulse}`} />
        </td>
      ))}
    </tr>
  ));
}

// Keep the mobile card slots and the desktop sticky column in the same table.
const compactLayout = [
  "border-spacing-0!",
  "@min-[621px]:[&_tbody_tr]:h-15!",
  "@min-[621px]:[&_th]:h-9! @min-[621px]:[&_th]:bg-surface-muted! @min-[621px]:[&_th]:text-text-secondary! @min-[621px]:[&_th]:text-(length:--text-xs)!",
  "@min-[621px]:[&_th[data-primary]]:[--cell-fill:var(--surface-muted)]!",
  "@min-[621px]:[&_td]:rounded-none! @min-[621px]:[&_td]:border-x-0! @min-[621px]:[&_td]:border-b-0! @min-[621px]:[&_td]:py-2!",
  "@min-[621px]:[&_:is(th,td)]:px-2! @min-[1100px]:[&_:is(th,td)]:px-3! @min-[621px]:[&_:is(th,td):first-child]:pl-4! @min-[621px]:[&_:is(th,td):last-child]:pr-4!",
  "@max-[621px]:[&_tbody_tr]:m-0! @max-[621px]:[&_tbody_tr]:rounded-none! @max-[621px]:[&_tbody_tr]:border-x-0! @max-[621px]:[&_tbody_tr]:border-b-0! @max-[621px]:[&_tbody_tr:first-child]:border-t-0!",
].join(" ");

// The card already has six tracks. Use three equal fields where they fit,
// keeping the last two balanced when the visitor has hidden one column.
function compactFields(roles: DataColumnMobileRole[]) {
  const fields = roles.filter(role => role === "meta").length;
  if (fields === 3 || fields === 6) return "@min-[360px]:@max-[621px]:[&_td[data-mobile-role=meta]]:col-span-2!";
  if (fields === 5) return "@min-[360px]:@max-[621px]:[&_td[data-mobile-role=meta]:nth-child(-n+3_of_[data-mobile-role=meta])]:col-span-2!";
  return "";
}

export function SortableDataTable<T extends Record<string, unknown>>({ rows, columns, rowKey, caption = "Data table", emptyMessage = "No rows to show", emptyContent, busy, showSkeleton, minWidth, compact = false, stickyFirstColumn, mobileMode = "scroll", defaultSort, onSortChange, selectable = false, onRowClick: onRowClickProp, selectedKeys, defaultSelectedKeys, onSelectionChange, itemName = { one: "条", other: "条" } }: SortableDataTableProps<T>) {
  const reduced = useReducedMotion() ?? false;
  const wrapperRef = useRef<HTMLDivElement>(null);
  const tableRef = useRef<HTMLTableElement>(null);
  const selectAllRef = useRef<HTMLInputElement>(null);
  const anchor = useRef<string | null>(null);
  const [sort, setSort] = useState<SortState | null>(defaultSort ?? null);
  const [announcement, setAnnouncement] = useState("");
  const [internalSelection, setInternalSelection] = useState<string[]>(defaultSelectedKeys ?? []);
  const selection = useMemo(() => new Set(selectedKeys ?? internalSelection), [internalSelection, selectedKeys]);

  const sortedRows = useMemo(() => {
    if (!sort) return rows;
    return rows.map((row, index) => ({ row, index })).sort((a, b) => {
      const left = comparable(a.row[sort.key]);
      const right = comparable(b.row[sort.key]);
      // Empty values stay at the bottom in both directions.
      if (isEmpty(left) || isEmpty(right)) return isEmpty(left) === isEmpty(right) ? a.index - b.index : isEmpty(left) ? 1 : -1;
      const result = typeof left === "number" && typeof right === "number" ? left - right : collator.compare(String(left), String(right));
      return (sort.direction === "asc" ? result : -result) || a.index - b.index;
    }).map(entry => entry.row);
  }, [rows, sort]);

  const numeric = useMemo(() => new Set(columns.filter(column => column.numeric ?? (rows.some(row => typeof row[column.key] === "number") && rows.every(row => typeof row[column.key] === "number" || isEmpty(row[column.key])))).map(column => column.key)), [columns, rows]);
  const mobileRoles = useMemo<DataColumnMobileRole[]>(() => {
    const explicitTitle = columns.findIndex(column => column.mobileRole === "title");
    const titleIndex = explicitTitle >= 0 ? explicitTitle : 0;
    return columns.map((column, index) => column.mobileRole ?? (index === titleIndex ? "title" : "meta"));
  }, [columns]);
  const hasSortable = useMemo(() => columns.some(column => column.sortable !== false), [columns]);
  const hasSubtitle = mobileRoles.includes("subtitle");
  const hasStatus = mobileRoles.includes("status");
  const hasBodyFields = mobileRoles.some(role => role === "meta" || role === "wide");
  const keys = useMemo(
    () => sortedRows.map(row => String(typeof rowKey === "function" ? rowKey(row) : row[rowKey])),
    [sortedRows, rowKey],
  );
  const order = useMemo(() => keys.join("\u0000"), [keys]);
  const selectedCount = useMemo(() => keys.filter(key => selection.has(key)).length, [keys, selection]);
  const allSelected = keys.length > 0 && selectedCount === keys.length;
  const animateRows = !reduced && sortedRows.length <= 40;
  const hasRows = rows.length > 0;
  const empty = !hasRows && !showSkeleton;

  // Measure the natural column widths once, then hold them with a fixed layout so nothing reflows while rows move.
  const signature = [selectable ? "select" : "", ...columns.map(column => column.key)].join("\u0000");
  const [locked, setLocked] = useState<{ signature: string; widths: Record<string, number> } | null>(null);
  const widths = locked?.signature === signature ? locked.widths : null;
  useLayoutEffect(() => {
    const table = tableRef.current;
    if (!table || widths || !hasRows) return;
    const measure = () => {
      const containerWidth = wrapperRef.current?.getBoundingClientRect().width ?? 0;
      const total = table.getBoundingClientRect().width;
      if (!total || containerWidth <= 620 || getComputedStyle(table).display !== "table") return false;
      const next: Record<string, number> = {};
      table.querySelectorAll<HTMLElement>("thead th[data-key]").forEach(cell => { next[cell.dataset.key ?? ""] = cell.getBoundingClientRect().width / total * 100; });
      setLocked({ signature, widths: next });
      return true;
    };
    if (measure()) return;
    const observer = new ResizeObserver(() => { if (measure()) observer.disconnect(); });
    observer.observe(wrapperRef.current ?? table);
    return () => observer.disconnect();
  }, [signature, widths, hasRows]);

  // A still tint under the sorted column fills the gaps that open while rows pass each other.
  const [band, setBand] = useState<{ left: number; width: number } | null>(null);
  const seenSort = useRef(false);
  useLayoutEffect(() => {
    const table = tableRef.current;
    const key = sort?.key;
    const update = () => {
      const cell = key ? table?.querySelector<HTMLElement>(`thead th[data-key="${CSS.escape(key)}"]`) : null;
      setBand(current => !cell ? null : current?.left === cell.offsetLeft && current.width === cell.offsetWidth ? current : { left: cell.offsetLeft, width: cell.offsetWidth });
    };
    update();
    if (!table || !key) return;
    // On a phone the header is a scrolling strip of sort controls; keep the active one in view.
    const cell = table.querySelector<HTMLElement>(`thead th[data-key="${CSS.escape(key)}"]`);
    const strip = cell?.parentElement;
    if (cell && strip && strip.scrollWidth > strip.clientWidth && getComputedStyle(table).display !== "table") {
      const bounds = strip.getBoundingClientRect(), target = cell.getBoundingClientRect(), inset = 8;
      const start = Math.max(bounds.left, strip.querySelector("th:not([data-key])")?.getBoundingClientRect().right ?? bounds.left) + inset;
      const shift = target.right > bounds.right - inset ? target.right - bounds.right + inset : target.left < start ? target.left - start : 0;
      if (shift) strip.scrollTo({ left: strip.scrollLeft + shift, behavior: reduced || !seenSort.current ? "auto" : "smooth" });
    }
    seenSort.current = true;
    const observer = new ResizeObserver(update);
    observer.observe(table);
    return () => observer.disconnect();
  }, [reduced, sort?.key, widths]);

  const shownCount = selectedCount || keys.length;
  const noun = selectedCount ? "项已选" : keys.length === 1 ? itemName.one : itemName.other;
  const [lastCount, setLastCount] = useState(shownCount);
  const [countDirection, setCountDirection] = useState(1);
  if (shownCount !== lastCount) { setLastCount(shownCount); setCountDirection(shownCount > lastCount ? 1 : -1); }

  function sortBy(column: DataColumn<T>) {
    const next: SortState = { key: column.key, direction: sort?.key === column.key && sort.direction === "asc" ? "desc" : "asc" };
    setSort(next);
    onSortChange?.(next);
    setAnnouncement(`已按${column.label}${next.direction === "asc" ? "升序" : "降序"}排列`);
  }

  function commit(next: Set<string>) {
    const list = keys.filter(key => next.has(key));
    if (selectedKeys === undefined) setInternalSelection(list);
    onSelectionChange?.(list);
    setAnnouncement(list.length ? `本页 ${keys.length} 项，已选 ${list.length} 项` : "已取消选择");
  }

  function toggleRow(key: string, extend: boolean) {
    const next = new Set(selection);
    const checked = !selection.has(key);
    const from = extend && anchor.current ? keys.indexOf(anchor.current) : -1;
    const to = keys.indexOf(key);
    (from < 0 ? [key] : keys.slice(Math.min(from, to), Math.max(from, to) + 1)).forEach(item => checked ? next.add(item) : next.delete(item));
    anchor.current = key;
    commit(next);
  }

  function clearSelection() {
    commit(new Set());
    selectAllRef.current?.focus();
  }

  function handleRowClick(event: ReactMouseEvent<HTMLTableRowElement>, row: T, key: string) {
    // Portal clicks bubble through React even when the dialog is outside the row.
    if (!(event.target instanceof Element) || !event.currentTarget.contains(event.target)) return;
    if (
      event.target.closest(
        "a, button, input, label, select, textarea, [role='button'], [aria-haspopup], [contenteditable='true'], [data-select-cell]",
      ) ||
      window.getSelection()?.toString()
    )
      return;
    if (onRowClickProp) {
      onRowClickProp(row);
      return;
    }
    if (!selectable) return;
    toggleRow(key, event.shiftKey);
    // Keep the keyboard path where the pointer left off, so arrows continue from this row.
    event.currentTarget.querySelector<HTMLInputElement>("input[type='checkbox']")?.focus({ preventScroll: true });
  }

  /** Arrows walk the header controls and the row checkboxes; Escape clears the selection. */
  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    const target = event.target;
    if (!(target instanceof HTMLElement) || !event.currentTarget.contains(target)) return;
    if (event.key === "Escape" && selectedCount) {
      event.preventDefault();
      event.stopPropagation();
      if (target.dataset.clear !== undefined) clearSelection(); else commit(new Set());
      return;
    }
    const nav = target.dataset.nav;
    if (!nav) return;
    const list = (name: string) => [...event.currentTarget.querySelectorAll<HTMLElement>(`[data-nav="${name}"]`)];
    const items = list(nav);
    const index = items.indexOf(target);
    const steps: Record<string, [HTMLElement[], number]> = nav === "head"
      ? { ArrowRight: [items, index + 1], ArrowLeft: [items, index - 1], Home: [items, 0], End: [items, items.length - 1], ...(target === selectAllRef.current ? { ArrowDown: [list("row"), 0] } : {}) }
      : { ArrowDown: [items, index + 1], ArrowUp: index === 0 && selectAllRef.current ? [[selectAllRef.current], 0] : [items, index - 1], Home: [items, 0], End: [items, items.length - 1] };
    const step = steps[event.key];
    const next = step?.[0][step[1]];
    if (!next) return;
    event.preventDefault();
    next.focus();
  }

  const trackScroll = Boolean(stickyFirstColumn || mobileMode === "scroll");

  // Native focus scrolling considers a control behind the sticky column visible.
  function revealFocus(event: FocusEvent<HTMLDivElement>) {
    const { currentTarget: scroller, target } = event;
    if (!scroller.scrollLeft || !scroller.contains(target) || !target.matches(":focus-visible")) return;
    const pinned = target.closest("tr")?.querySelector("[data-primary]");
    if (!pinned || pinned.contains(target)) return;
    const gap = target.getBoundingClientRect().left - pinned.getBoundingClientRect().right;
    if (gap < 4) scroller.scrollLeft += gap - 4;
  }

  return <div ref={wrapperRef} className={styles.wrapper} data-mobile-mode={mobileMode} onKeyDown={onKeyDown}>
    <div className={styles.scroller} data-mobile-mode={mobileMode} onFocus={compact && stickyFirstColumn ? revealFocus : undefined} onScroll={trackScroll ? event => {
      const scroller = event.currentTarget;
      scroller.toggleAttribute("data-scrolled", scroller.scrollLeft > 0);
    } : undefined}>
      {band ? <span className={styles.band} style={{ left: band.left, width: band.width }} aria-hidden="true" /> : null}
      <table ref={tableRef} role="table" className={compact ? `${styles.table} ${compactLayout} ${compactFields(mobileRoles)}` : styles.table} style={minWidth === undefined ? undefined : { "--table-min-width": `${minWidth}px` } as CSSProperties} data-sticky-first={stickyFirstColumn || undefined} data-mobile-mode={mobileMode} data-empty={empty || undefined} data-fixed={widths && !empty ? "" : undefined} data-selectable={selectable || undefined} data-clickable={Boolean(onRowClickProp) || undefined} data-has-sortable={hasSortable || undefined} data-has-subtitle={hasSubtitle || undefined} data-has-status={hasStatus || undefined} data-has-body-fields={hasBodyFields || undefined}>
        <caption>{caption}</caption>
        <colgroup>
          {selectable ? <col className={styles.selectCol} /> : null}
          {columns.map((column, index) => {
            const width = column.width ?? (widths && index > 0 ? `${widths[column.key]}%` : undefined);
            return <col key={column.key} style={empty ? undefined : { width }} />;
          })}
        </colgroup>
        <thead role="rowgroup"><tr role="row">
          {selectable ? <th scope="col" role="columnheader" className={styles.selectCell}><SelectBox inputRef={selectAllRef} checked={allSelected} mixed={selectedCount > 0 && !allSelected} disabled={!hasRows} label="全选本页" nav="head" reduced={reduced} onToggle={() => commit(allSelected ? new Set() : new Set(keys))} /></th> : null}
          {columns.map((column, index) => {
            const active = sort?.key === column.key;
            const sortable = column.sortable !== false;
            return <th key={column.key} scope="col" role="columnheader" data-key={column.key} data-primary={index === 0 || undefined} data-sorted={active || undefined} data-numeric={numeric.has(column.key) || undefined} data-sortable={sortable || undefined} aria-sort={!sortable ? undefined : active ? (sort.direction === "asc" ? "ascending" : "descending") : "none"}>
              {sortable ? <button className={styles.sortButton} type="button" data-nav="head" onClick={() => sortBy(column)} aria-label={`按${column.label}排序${active ? `，当前为${sort.direction === "asc" ? "升序" : "降序"}` : ""}`}>
                <span className={styles.sortInner}><span>{column.label}</span><SortGlyph active={active} descending={active && sort.direction === "desc"} reduced={reduced} /></span>
              </button> : column.label}
            </th>;
          })}
        </tr></thead>
        <tbody role="rowgroup" aria-busy={busy}>{hasRows ? sortedRows.map((row, index) => {
          const key = keys[index]!;
          const selected = selectable && selection.has(key);
          return <motion.tr key={key} role="row" layout={animateRows ? "position" : false} layoutDependency={animateRows ? order : undefined} transition={motionTokens.spring.smooth} data-selected={selected || undefined} onClick={event => handleRowClick(event, row, key)} onMouseDown={event => { if (selectable && event.shiftKey && (!onRowClickProp || (event.target as HTMLElement).closest("[data-select-cell]"))) event.preventDefault(); }}>
            {selectable ? <td role="cell" data-select-cell="" className={styles.selectCell}><SelectBox checked={selected} label={`选择 ${String(row[columns[0]?.key as string] ?? key)}`} nav="row" reduced={reduced} onToggle={extend => toggleRow(key, extend)} /></td> : null}
            {columns.map((column, columnIndex) => <td key={column.key} role="cell" data-label={column.label} data-primary={columnIndex === 0 || undefined} data-mobile-role={mobileRoles[columnIndex]} data-sorted={sort?.key === column.key || undefined} data-numeric={numeric.has(column.key) || undefined}>{column.render ? column.render(row[column.key], row) : String(row[column.key] ?? "–")}</td>)}
          </motion.tr>;
        }) : showSkeleton ? <SkeletonRows columns={columns} mobileRoles={mobileRoles} numeric={numeric} selectable={selectable} /> : (
          <tr role="row" data-placeholder="empty">
            <td role="cell" className={styles.empty} colSpan={columns.length + (selectable ? 1 : 0)}>
              <div className={styles.emptyContent}>{emptyContent ?? emptyMessage}</div>
            </td>
          </tr>
        )}</tbody>
      </table>
    </div>
    {selectable && hasRows ? <div className={styles.footer}>
      <span className={styles.srOnly}>{shownCount} {noun}</span>
      <span className={styles.count} data-active={selectedCount > 0 || undefined} aria-hidden="true">
        <Swap className={styles.number} value={String(shownCount)} direction={countDirection} reduced={reduced} />
        <Swap value={noun} direction={selectedCount ? 1 : -1} reduced={reduced} />
      </span>
      <AnimatePresence initial={false}>{selectedCount ? <motion.button key="clear" type="button" className={styles.clear} data-clear="" onClick={clearSelection} initial={reduced ? { opacity: 0 } : { opacity: 0, scale: .96, filter: blur(motionTokens.blur.soft) }} animate={{ opacity: 1, scale: 1, filter: blur(0) }} exit={reduced ? { opacity: 0, transition: instant } : { opacity: 0, scale: .98, filter: blur(motionTokens.blur.subtle), transition: leave }} transition={reduced ? instant : enter} whileTap={reduced ? undefined : { scale: .97, transition: { duration: motionTokens.duration.instant } }}>取消选择</motion.button> : null}</AnimatePresence>
    </div> : null}
    <p className={styles.srOnly} role="status">{announcement}</p>
  </div>;
}

export default SortableDataTable;
