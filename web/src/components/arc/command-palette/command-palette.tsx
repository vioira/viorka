"use client";

import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { KeyboardEvent as ReactKeyboardEvent, ReactNode, Ref } from "react";
import { AnimatePresence, animate, motion, useMotionValue, useReducedMotion } from "motion/react";
import type { Transition, ValueAnimationTransition, Variants } from "motion/react";
import { Command as CommandIcon, CornerDownLeft, Loader2, Search, X } from "lucide-react";
import { motionTokens } from "../lib/motion-tokens";
import styles from "./command-palette.module.css";

export interface CommandItem {
  id: string;
  label: string;
  description?: string;
  group?: string;
  keywords?: string[];
  icon?: ReactNode;
  shortcut?: string;
  /** Viorka: server-matched entity items bypass client-side filtering while keeping match highlights. */
  skipFilter?: boolean;
}

export interface CommandPaletteProps {
  items: CommandItem[];
  placeholder?: string;
  onSelect?: (item: CommandItem) => void;
  onClose?: () => void;
  label?: string;
  /** Focus the search field on mount, for a palette that opens on demand. */
  autoFocus?: boolean;
  /** Viorka: controlled search query for hybrid local + remote entity search. */
  query?: string;
  onQueryChange?: (value: string) => void;
  /** Viorka: fallback group title for ungrouped items. */
  defaultGroup?: string;
  /** Viorka: swap leading search icon to a spinner while remote results load. */
  loading?: boolean;
  /** Viorka: max input length matching backend search limits. */
  maxLength?: number;
  /** Viorka: set false when an outer modal controller owns the global Cmd/Ctrl+K shortcut. */
  captureShortcut?: boolean;
  /** Viorka: show the inline ⌘K keycap inside the search row (disable inside modal dialogs). */
  showShortcutBadge?: boolean;
  /** Viorka: show per-group item counts on group headings. */
  showGroupCounts?: boolean;
  /** Viorka: keep group order as provided in `items` while ranking items within each group. */
  preserveGroupOrder?: boolean;
  /** Viorka: disable internal mount animation when an outer DialogContent animates the panel. */
  animateEntry?: boolean;
  /** Viorka: optional slot below the search row (e.g. scope filter tabs). */
  headerExtra?: ReactNode;
  /** Viorka: optional non-blocking inline status strip below the results list. */
  statusBar?: ReactNode;
  /** Viorka: optional keyboard hint footer (auto-hidden on narrow screens). */
  footer?: ReactNode;
  /** Viorka: caller-owned empty content. */
  renderEmpty?: (query: string) => ReactNode;
  /** Viorka: inspect/intercept key events before default palette navigation (e.g. Tab scope cycling). */
  onInputKeyDown?: (event: ReactKeyboardEvent<HTMLInputElement>) => void;
  /** Viorka: expose input element ref for modal focus management. */
  inputRef?: Ref<HTMLInputElement>;
  /** Viorka: reset active highlight to the top item whenever this key changes (e.g. scope tab switch). */
  resetKey?: string | number;
  className?: string;
}

const enter: Transition = { duration: motionTokens.duration.standard, ease: [...motionTokens.ease.enter] };
const leave: Transition = { duration: motionTokens.duration.instant, ease: [...motionTokens.ease.standard] };
const GLIDE_ROWS = 6;
/** Rows fade out while the rest glide into their place; when the list snaps they leave at once so nothing overlaps the new rows. */
const rowExit: Variants = { exit: (glide: boolean) => ({ opacity: 0, transition: glide ? leave : { duration: 0 } }) };

type Range = [start: number, end: number];
interface Ranked { item: CommandItem; score: number; ranges: Range[]; order: number }

/** The first index where `word` starts a word of `text`, or -1. */
function wordStart(text: string, word: string) {
  for (let at = text.indexOf(word); at !== -1; at = text.indexOf(word, at + 1)) {
    if (at === 0 || !/[\p{L}\p{N}]/u.test(text.charAt(at - 1))) return at;
  }
  return -1;
}

/** Letters typed in order, starting at a word, within a short span: "dup pr" finds "Duplicate project". */
function subsequence(text: string, word: string): Range[] | null {
  if (word.length < 2) return null;
  for (let start = text.indexOf(word.charAt(0)); start !== -1; start = text.indexOf(word.charAt(0), start + 1)) {
    if (start > 0 && /[\p{L}\p{N}]/u.test(text.charAt(start - 1))) continue;
    const ranges: Range[] = [[start, start + 1]];
    let at = start;
    for (let i = 1; i < word.length && at !== -1; i++) {
      at = text.indexOf(word.charAt(i), at + 1);
      if (at === -1) break;
      const last = ranges[ranges.length - 1];
      if (last && last[1] === at) last[1] = at + 1; else ranges.push([at, at + 1]);
    }
    if (at !== -1 && at - start < word.length * 3) return ranges;
  }
  return null;
}

/** Scores one search word across CJK and Latin labels, keywords, descriptions, and groups. */
function scoreWord(item: CommandItem, label: string, word: string): { score: number; ranges: Range[] } | null {
  const inLabel = wordStart(label, word);
  if (inLabel === 0) return { score: 100, ranges: [[0, word.length]] };
  if (inLabel > 0) return { score: 80, ranges: [[inLabel, inLabel + word.length]] };
  const inside = label.indexOf(word);
  if (inside >= 0) return { score: 60, ranges: [[inside, inside + word.length]] };
  if (item.keywords?.some(keyword => wordStart(keyword.toLowerCase(), word) !== -1)) return { score: 45, ranges: [] };
  if (item.keywords?.some(keyword => keyword.toLowerCase().includes(word))) return { score: 35, ranges: [] };
  if (item.description) {
    const desc = item.description.toLowerCase();
    if (wordStart(desc, word) !== -1) return { score: 28, ranges: [] };
    if (desc.includes(word)) return { score: 22, ranges: [] };
  }
  if (item.group && item.group.toLowerCase().includes(word)) return { score: 18, ranges: [] };
  const loose = subsequence(label, word);
  return loose ? { score: 10, ranges: loose } : null;
}

/** Computes highlight ranges inside `text` for any query words (also used on server-matched items). */
function matchRanges(text: string, words: string[]): Range[] {
  if (!words.length) return [];
  const lower = text.toLowerCase();
  const ranges: Range[] = [];
  for (const word of words) {
    const at = lower.indexOf(word);
    if (at >= 0) ranges.push([at, at + word.length]);
  }
  return ranges;
}

/** Returns whether a CommandItem matches the search query using the palette's exact scoring rules. */
export function matchesCommandQuery(item: CommandItem, query: string): boolean {
  const words = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  if (!words.length || item.skipFilter) return true;
  const label = item.label.toLowerCase();
  return words.every(word => scoreWord(item, label, word) !== null);
}

/** Every word of the query has to match somewhere; best matches rank first, ties preserve input order. */
function rank(items: CommandItem[], query: string): Ranked[] {
  const words = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  if (!words.length) return items.map((item, order) => ({ item, score: 0, ranges: [], order }));
  const ranked: Ranked[] = [];
  items.forEach((item, order) => {
    const label = item.label.toLowerCase();
    if (item.skipFilter) {
      let score = 50;
      const ranges = matchRanges(item.label, words);
      if (ranges.length) score += 30;
      ranked.push({ item, score, ranges, order });
      return;
    }
    let score = 0;
    const ranges: Range[] = [];
    for (const word of words) {
      const match = scoreWord(item, label, word);
      if (!match) return;
      score += match.score;
      ranges.push(...match.ranges);
    }
    ranked.push({ item, score, ranges, order });
  });
  return ranked.sort((a, b) => b.score - a.score || a.order - b.order);
}

/** Highlights matched substrings without disrupting typography weight hierarchy. */
function Highlighted({ text, ranges }: { text: string; ranges: Range[] }) {
  if (!ranges.length) return text;
  const marked = new Array<boolean>(text.length).fill(false);
  for (const [start, end] of ranges) {
    for (let i = Math.max(0, start); i < Math.min(text.length, end); i++) marked[i] = true;
  }
  const parts: ReactNode[] = [];
  for (let i = 0; i < text.length;) {
    let end = i;
    while (end < text.length && marked[end] === marked[i]) end++;
    parts.push(
      marked[i]
        ? <mark key={i} className={styles.match}>{text.slice(i, end)}</mark>
        : text.slice(i, end),
    );
    i = end;
  }
  return parts;
}

/** "⌘ K" or "Shift+D" becomes one keycap per key. */
const keysOf = (shortcut: string) => shortcut.split(/\s+|\+(?=.)/).filter(Boolean);

export function CommandPalette({
  items,
  placeholder = "搜索命令",
  onSelect,
  onClose,
  label = "搜索控制台",
  autoFocus = false,
  query: controlledQuery,
  onQueryChange,
  defaultGroup = "操作",
  loading = false,
  maxLength,
  captureShortcut = true,
  showShortcutBadge = true,
  showGroupCounts = false,
  preserveGroupOrder = false,
  animateEntry = true,
  headerExtra,
  statusBar,
  footer,
  renderEmpty,
  onInputKeyDown,
  inputRef: externalInputRef,
  resetKey,
  className,
}: CommandPaletteProps) {
  const inputId = useId();
  const [internalQuery, setInternalQuery] = useState("");
  const isControlled = controlledQuery !== undefined;
  const query = isControlled ? controlledQuery : internalQuery;
  const setQuery = (next: string) => {
    if (!isControlled) setInternalQuery(next);
    onQueryChange?.(next);
  };

  const [activeIndex, setActiveIndex] = useState<number | null>(null);
  const [prevResetKey, setPrevResetKey] = useState(resetKey);
  if (resetKey !== prevResetKey) {
    setPrevResetKey(resetKey);
    setActiveIndex(null);
  }
  const [listHeight, setListHeight] = useState<number | "auto">("auto");
  const reduced = useReducedMotion();
  const inputRef = useRef<HTMLInputElement>(null);
  const listRef = useRef<HTMLDivElement>(null);
  const lastPointer = useRef({ x: -1, y: -1 });
  const highlightShown = useRef(false);
  /** Keyboard moves land the highlight instantly; only pointer moves glide. */
  const keyboardMove = useRef(false);
  const highlightY = useMotionValue(0);
  const highlightHeight = useMotionValue(0);
  const highlightOpacity = useMotionValue(0);

  const assignInputRef = (node: HTMLInputElement | null) => {
    inputRef.current = node;
    if (typeof externalInputRef === "function") externalInputRef(node);
    else if (externalInputRef) externalInputRef.current = node;
  };

  const queryWords = useMemo(
    () => query.trim().toLowerCase().split(/\s+/).filter(Boolean),
    [query],
  );

  // Groups follow either input order (preserveGroupOrder) or best-match order, so arrow keys walk what you see.
  const { groupedItems, filtered, rangesById } = useMemo(() => {
    const ranked = rank(items, query);
    const grouped = new Map<string, Ranked[]>();
    if (preserveGroupOrder) {
      for (const item of items) {
        const group = item.group ?? defaultGroup;
        if (!grouped.has(group)) grouped.set(group, []);
      }
    }
    for (const entry of ranked) {
      const group = entry.item.group ?? defaultGroup;
      const bucket = grouped.get(group);
      if (bucket) bucket.push(entry);
      else grouped.set(group, [entry]);
    }
    const flat: CommandItem[] = [];
    const groups = [...grouped.entries()]
      .filter(([, entries]) => entries.length > 0)
      .map(([group, entries]) => [group, entries.map(({ item }) => ({ item, index: flat.push(item) - 1 }))] as const);
    return {
      groupedItems: groups,
      filtered: flat,
      rangesById: new Map(ranked.map(entry => [entry.item.id, entry.ranges])),
    };
  }, [items, query, defaultGroup, preserveGroupOrder]);

  const [shift, setShift] = useState({ list: filtered, glide: true });
  if (shift.list !== filtered) {
    const before = new Map(shift.list.map((item, index) => [item.id, index]));
    setShift({
      list: filtered,
      glide: filtered.every((item, index) => Math.abs((before.get(item.id) ?? index) - index) <= GLIDE_ROWS),
    });
  }
  const glide = shift.glide && !reduced;
  // The first result is active until the pointer or arrow keys pick another, so Enter always has a target.
  const safeActiveIndex = filtered.length ? Math.min(activeIndex ?? 0, filtered.length - 1) : -1;
  const activeId = filtered[safeActiveIndex]?.id;

  useEffect(() => {
    if (autoFocus) inputRef.current?.focus({ preventScroll: true });
  }, [autoFocus]);

  useEffect(() => {
    if (!captureShortcut) return;
    const focusShortcut = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k" && !event.shiftKey && !event.altKey) {
        event.preventDefault();
        inputRef.current?.focus();
      }
    };
    document.addEventListener("keydown", focusShortcut);
    return () => document.removeEventListener("keydown", focusShortcut);
  }, [captureShortcut]);

  // The results frame follows the list height, so filtering closes or opens the gap instead of snapping.
  useLayoutEffect(() => {
    const list = listRef.current;
    if (!list || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(([entry]) => {
      const measured = Math.round(entry?.borderBoxSize?.[0]?.blockSize ?? list.offsetHeight);
      if (measured > 0) setListHeight(measured);
    });
    observer.observe(list);
    return () => observer.disconnect();
  }, []);

  // One highlight follows the active result: it glides on a snappy spring for the pointer, lands instantly for arrow keys.
  useLayoutEffect(() => {
    const node = activeId ? document.getElementById(`${inputId}-${activeId}`) : null;
    if (!node) {
      highlightShown.current = false;
      animate(highlightOpacity, 0, { duration: reduced ? 0 : motionTokens.duration.instant });
      return;
    }
    const move: ValueAnimationTransition<number> =
      !highlightShown.current || reduced || keyboardMove.current ? { duration: 0 } : motionTokens.spring.snappy;
    let top = 0;
    for (
      let element: HTMLElement | null = node;
      element && element !== listRef.current;
      element = element.offsetParent as HTMLElement | null
    ) {
      top += element.offsetTop + (element === node ? 0 : element.clientTop);
    }
    animate(highlightY, top, move);
    animate(highlightHeight, node.offsetHeight, move);
    animate(highlightOpacity, 1, { duration: reduced ? 0 : motionTokens.duration.instant });
    highlightShown.current = true;
  }, [activeId, filtered, inputId, reduced, highlightY, highlightHeight, highlightOpacity]);

  useEffect(() => {
    if (!activeId) return;
    document.getElementById(`${inputId}-${activeId}`)?.scrollIntoView({ block: "nearest" });
  }, [activeId, inputId]);

  function choose(item: CommandItem) {
    onSelect?.(item);
    if (!isControlled) {
      setInternalQuery("");
      setActiveIndex(null);
      inputRef.current?.focus();
    }
  }

  function handleKeyDown(event: ReactKeyboardEvent<HTMLInputElement>) {
    if (event.nativeEvent.isComposing) return;
    onInputKeyDown?.(event);
    if (event.defaultPrevented) return;

    if (["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) keyboardMove.current = true;
    if (event.key === "ArrowDown" && filtered.length) {
      event.preventDefault();
      setActiveIndex((safeActiveIndex + 1) % filtered.length);
      return;
    }
    if (event.key === "ArrowUp" && filtered.length) {
      event.preventDefault();
      setActiveIndex((safeActiveIndex - 1 + filtered.length) % filtered.length);
      return;
    }
    if (event.key === "Home" && filtered.length) {
      event.preventDefault();
      setActiveIndex(0);
      return;
    }
    if (event.key === "End" && filtered.length) {
      event.preventDefault();
      setActiveIndex(filtered.length - 1);
      return;
    }
    const target = filtered[safeActiveIndex];
    if (event.key === "Enter" && target) {
      event.preventDefault();
      choose(target);
      return;
    }
    if (event.key === "Escape") {
      event.preventDefault();
      if (query) {
        event.stopPropagation();
        setQuery("");
        setActiveIndex(null);
      } else {
        onClose?.();
      }
    }
  }

  const trimmed = query.trim();

  return (
    <motion.div
      className={[styles.palette, className].filter(Boolean).join(" ")}
      initial={!animateEntry || reduced ? false : { opacity: 0, y: 6, scale: 0.98 }}
      animate={{ opacity: 1, y: 0, scale: 1 }}
      transition={
        !animateEntry || reduced
          ? { duration: 0 }
          : { default: motionTokens.spring.smooth, opacity: { duration: motionTokens.duration.fast, ease: [...motionTokens.ease.enter] } }
      }
    >
      <div className={styles.searchRow}>
        <span className={styles.searchIcon} aria-hidden="true">
          {loading ? (
            <Loader2 width={18} height={18} strokeWidth={1.75} className={styles.spinner} />
          ) : (
            <Search width={18} height={18} strokeWidth={1.75} />
          )}
        </span>
        <label className={styles.visuallyHidden} htmlFor={inputId}>{label}</label>
        <input
          ref={assignInputRef}
          id={inputId}
          role="combobox"
          aria-autocomplete="list"
          aria-expanded="true"
          aria-controls={`${inputId}-results`}
          aria-activedescendant={activeId ? `${inputId}-${activeId}` : undefined}
          maxLength={maxLength}
          value={query}
          onChange={event => {
            setQuery(event.target.value);
            setActiveIndex(null);
          }}
          onKeyDown={handleKeyDown}
          placeholder={placeholder}
          autoComplete="off"
          spellCheck={false}
        />
        <AnimatePresence mode="popLayout" initial={false}>
          {query ? (
            <motion.button
              key="clear"
              className={styles.clearButton}
              type="button"
              aria-label="清除搜索"
              onClick={() => {
                setQuery("");
                setActiveIndex(null);
                inputRef.current?.focus();
              }}
              initial={reduced ? false : { opacity: 0, scale: 0.7, filter: `blur(${motionTokens.blur.subtle}px)` }}
              animate={{ opacity: 1, scale: 1, filter: "blur(0px)" }}
              exit={
                reduced
                  ? { opacity: 0, transition: { duration: 0 } }
                  : { opacity: 0, scale: 0.7, filter: `blur(${motionTokens.blur.subtle}px)`, transition: leave }
              }
              transition={
                reduced
                  ? { duration: 0 }
                  : { default: motionTokens.spring.snappy, opacity: { duration: motionTokens.duration.instant } }
              }
            >
              <X width={15} height={15} strokeWidth={1.75} aria-hidden="true" />
            </motion.button>
          ) : null}
        </AnimatePresence>
        {onClose ? (
          <button
            className={styles.closeButton}
            type="button"
            aria-label="关闭搜索控制台"
            onClick={onClose}
          >
            <span className={styles.closeKeyText}>Esc</span>
            <X width={15} height={15} strokeWidth={1.75} className={styles.closeIcon} aria-hidden="true" />
          </button>
        ) : null}
        {showShortcutBadge ? <kbd className={styles.commandKey}>⌘ K</kbd> : null}
      </div>

      {headerExtra ? <div className={styles.headerExtra}>{headerExtra}</div> : null}

      <motion.div
        className={styles.resultsFrame}
        initial={false}
        animate={{ height: listHeight }}
        transition={reduced ? { duration: 0 } : motionTokens.spring.smooth}
      >
        <motion.div
          ref={listRef}
          layoutScroll
          id={`${inputId}-results`}
          className={styles.results}
          role="listbox"
          aria-label="搜索结果"
          aria-busy={loading || undefined}
        >
          <motion.span
            className={styles.highlight}
            style={{ y: highlightY, height: highlightHeight, opacity: highlightOpacity }}
            aria-hidden="true"
          />
          <AnimatePresence mode="wait" initial={false}>
            {filtered.length ? (
              <motion.div
                key="results"
                initial={reduced ? false : { opacity: 0 }}
                animate={{ opacity: 1 }}
                exit={reduced ? { opacity: 0, transition: { duration: 0 } } : { opacity: 0, transition: leave }}
                transition={enter}
              >
                <AnimatePresence mode="popLayout" initial={false} custom={glide}>
                  {groupedItems.map(([group, entries]) => (
                    <motion.div
                      layout={glide ? "position" : false}
                      className={styles.group}
                      role="group"
                      aria-label={group}
                      key={group}
                      variants={rowExit}
                      initial={reduced ? false : { opacity: 0 }}
                      animate={{ opacity: 1 }}
                      exit="exit"
                      transition={reduced ? { duration: 0 } : { default: enter, layout: motionTokens.spring.smooth }}
                    >
                      <div className={styles.groupHeading} aria-hidden="true">
                        <span>{group}</span>
                        {showGroupCounts ? <span className={styles.groupCount}>{entries.length}</span> : null}
                      </div>
                      <AnimatePresence mode="popLayout" initial={false} custom={glide}>
                        {entries.map(({ item, index }) => {
                          const isActive = index === safeActiveIndex;
                          const descRanges = item.description ? matchRanges(item.description, queryWords) : [];
                          return (
                            <motion.button
                              layout={glide ? "position" : false}
                              key={item.id}
                              id={`${inputId}-${item.id}`}
                              className={`${styles.result} ${isActive ? styles.activeResult : ""}`}
                              type="button"
                              role="option"
                              aria-selected={isActive}
                              tabIndex={-1}
                              onClick={() => choose(item)}
                              onPointerMove={event => {
                                // Ignore the synthetic moves browsers send while the list scrolls under a still pointer.
                                if (event.clientX === lastPointer.current.x && event.clientY === lastPointer.current.y) return;
                                lastPointer.current = { x: event.clientX, y: event.clientY };
                                keyboardMove.current = false;
                                if (index !== safeActiveIndex) setActiveIndex(index);
                              }}
                              variants={rowExit}
                              initial={reduced ? false : { opacity: 0 }}
                              animate={{ opacity: 1 }}
                              exit="exit"
                              transition={reduced ? { duration: 0 } : { default: enter, layout: motionTokens.spring.smooth }}
                            >
                              <span className={styles.itemIcon} aria-hidden="true">
                                {item.icon ?? <CommandIcon width={16} height={16} strokeWidth={1.75} />}
                              </span>
                              <span className={styles.resultCopy}>
                                <span className={styles.resultLabel}>
                                  <Highlighted text={item.label} ranges={rangesById.get(item.id) ?? []} />
                                </span>
                                {item.description ? (
                                  <span className={styles.resultDescription}>
                                    <Highlighted text={item.description} ranges={descRanges} />
                                  </span>
                                ) : null}
                              </span>
                              {item.shortcut ? (
                                <span className={styles.shortcut}>
                                  {keysOf(item.shortcut).map((key, i) => <kbd key={i}>{key}</kbd>)}
                                </span>
                              ) : isActive ? (
                                <span className={styles.activeCue} aria-hidden="true">
                                  <CornerDownLeft width={14} height={14} strokeWidth={1.75} />
                                </span>
                              ) : null}
                            </motion.button>
                          );
                        })}
                      </AnimatePresence>
                    </motion.div>
                  ))}
                </AnimatePresence>
              </motion.div>
            ) : (
              <motion.div
                key="empty"
                className={styles.empty}
                initial={reduced ? false : { opacity: 0, y: 6, filter: `blur(${motionTokens.blur.subtle}px)` }}
                animate={{ opacity: 1, y: 0, filter: "blur(0px)" }}
                exit={reduced ? { opacity: 0, transition: { duration: 0 } } : { opacity: 0, y: -4, transition: leave }}
                transition={enter}
              >
                {renderEmpty ? (
                  renderEmpty(trimmed)
                ) : (
                  <>
                    <span><Search width={20} height={20} strokeWidth={1.75} aria-hidden="true" /></span>
                    <strong>{trimmed ? `没有与「${trimmed}」匹配的结果` : "没有匹配结果"}</strong>
                    <small>可尝试更换关键词或清除搜索条件</small>
                  </>
                )}
              </motion.div>
            )}
          </AnimatePresence>
        </motion.div>
      </motion.div>

      {statusBar ? <div className={styles.statusBar}>{statusBar}</div> : null}
      {footer ? <div className={styles.footer}>{footer}</div> : null}

      <span className={styles.visuallyHidden} role="status" aria-live="polite">
        {trimmed ? (filtered.length ? `共找到 ${filtered.length} 项结果` : "没有匹配结果") : ""}
      </span>
    </motion.div>
  );
}

export default CommandPalette;
