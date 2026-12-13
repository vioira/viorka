// Adapted from Lorenzo Cabra's macOS Magnifying Dock (Bencho, MIT).
// Source: https://bencho.dev/blocks/dock
import type { LucideIcon } from 'lucide-react';
import { useReducedMotion } from 'motion/react';
import {
  type PointerEvent,
  type Ref,
  type RefObject,
  useCallback,
  useLayoutEffect,
  useRef,
  useState,
} from 'react';
import './GlassDock.css';

export interface GlassDockItem {
  key: string;
  path?: string;
  label: string;
  icon: LucideIcon;
  active?: boolean;
  ariaLabel?: string;
  ariaCurrent?: 'page' | 'true';
  ariaHasPopup?: 'dialog' | 'menu';
  ariaExpanded?: boolean;
  buttonRef?: Ref<HTMLButtonElement>;
}

export interface GlassDockProps {
  items: GlassDockItem[];
  onSelect: (key: string) => void;
  ariaLabel?: string;
  magnify?: number;
  spread?: number;
  lift?: number;
  labels?: boolean;
  className?: string;
}

export function GlassDock({
  items,
  onSelect,
  ariaLabel = '主导航',
  magnify = 1.32,
  spread = 2,
  lift = 8,
  labels = true,
  className,
}: GlassDockProps) {
  const [hover, setHover] = useState<number | null>(null);
  const [focused, setFocused] = useState<number | null>(null);
  const reduced = useReducedMotion();
  const bar = useRef<HTMLElement>(null);
  const down = useRef<number | null>(null);
  const startY = useRef(0);
  const chose = useRef(false);
  const centersRef = useRef<number[]>([]);

  const measureCenters = useCallback(() => {
    const next: number[] = [];
    bar.current?.querySelectorAll('.gdock-item').forEach((item) => {
      const { left, width } = item.getBoundingClientRect();
      next.push(left + width / 2);
    });
    centersRef.current = next;
    return next;
  }, []);

  useLayoutEffect(() => {
    void items.length;
    const nav = bar.current;
    if (!nav) return;
    measureCenters();
    if (typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(() => {
      measureCenters();
    });
    observer.observe(nav);
    return () => observer.disconnect();
  }, [items.length, measureCenters]);

  function at(clientX: number, refresh = false) {
    const centers =
      refresh || centersRef.current.length !== items.length ? measureCenters() : centersRef.current;
    let best: number | null = null;
    let gap = Infinity;
    for (let i = 0; i < centers.length; i += 1) {
      const center = centers[i];
      if (center === undefined) continue;
      const distance = Math.abs(clientX - center);
      if (distance < gap) {
        best = i;
        gap = distance;
      }
    }
    return best;
  }

  function track(event: PointerEvent<HTMLElement>, refresh = false) {
    if (event.pointerType !== 'mouse' && down.current !== event.pointerId) return;
    setHover(at(event.clientX, refresh));
  }

  return (
    <nav
      className={className ? `gdock ${className}` : 'gdock'}
      aria-label={ariaLabel}
      ref={bar}
      onPointerEnter={() => {
        measureCenters();
      }}
      onPointerDownCapture={(event) => {
        if (!event.isPrimary || event.button !== 0) return;
        down.current = event.pointerId;
        startY.current = event.clientY;
        chose.current = false;
        track(event, true);
      }}
      onPointerMoveCapture={(event) => track(event)}
      onPointerUpCapture={(event) => {
        if (down.current !== event.pointerId) return;
        down.current = null;
        if (event.pointerType === 'mouse') return;
        // Touch may send a click to the item where the gesture began, not where it ended.
        chose.current = true;
        setHover(null);
        const index = at(event.clientX);
        const bounds = bar.current?.getBoundingClientRect();
        if (
          index !== null &&
          items[index] &&
          bounds &&
          event.clientX >= bounds.left &&
          event.clientX <= bounds.right &&
          Math.abs(event.clientY - startY.current) < 24
        ) {
          onSelect(items[index].key);
        }
      }}
      onPointerCancelCapture={(event) => {
        if (down.current !== event.pointerId) return;
        down.current = null;
        setHover(null);
      }}
      onPointerLeave={(event) => {
        if (event.pointerType === 'mouse' || down.current === null) setHover(null);
      }}
    >
      {items.map(
        (
          {
            key,
            path,
            label,
            icon: Icon,
            active,
            ariaLabel,
            ariaCurrent,
            ariaHasPopup,
            ariaExpanded,
            buttonRef,
          },
          i,
        ) => {
          const d = hover === null ? Infinity : Math.abs(i - hover);
          // Bencho's raised-cosine falloff moves only the glyph; hitboxes stay fixed.
          const f = reduced || d > spread ? 0 : (1 + Math.cos((Math.PI * d) / (spread + 1))) / 2;
          return (
            <button
              key={key}
              type="button"
              ref={buttonRef}
              className="gdock-item"
              data-route-intent={path}
              aria-label={ariaLabel ?? label}
              aria-current={ariaCurrent}
              aria-haspopup={ariaHasPopup}
              aria-expanded={ariaExpanded}
              data-near={d <= 1 ? d : undefined}
              data-active={Boolean(active)}
              onClick={(event) => {
                if (chose.current && event.detail !== 0) return;
                onSelect(key);
              }}
              onFocus={(event) => {
                if (event.currentTarget.matches(':focus-visible')) setFocused(i);
              }}
              onBlur={() => setFocused(null)}
            >
              <span
                aria-hidden="true"
                className="gdock-glyph"
                style={{ transform: `translateY(${-lift * f}px) scale(${1 + (magnify - 1) * f})` }}
              >
                <Icon size={20} strokeWidth={1.75} />
              </span>
              <span className="gdock-label" aria-hidden="true">
                {label}
              </span>
              <span className="gdock-dot" data-on={Boolean(active)} aria-hidden="true" />
            </button>
          );
        },
      )}
      {labels && <DockTip bar={bar} at={hover ?? focused} items={items} />}
    </nav>
  );
}

function DockTip({
  bar,
  at,
  items,
}: {
  bar: RefObject<HTMLElement | null>;
  at: number | null;
  items: GlassDockItem[];
}) {
  const [last, setLast] = useState(0);
  const [place, setPlace] = useState<{ x: number; w: number } | null>(null);
  const [ready, setReady] = useState(false);
  const word = useRef<HTMLSpanElement>(null);
  if (at !== null && at !== last) setLast(at);
  const safeLast = Math.min(last, items.length - 1);
  const label = items[safeLast]?.label;

  useLayoutEffect(() => {
    const nav = bar.current;
    const item = nav?.querySelectorAll<HTMLElement>('.gdock-item')[safeLast];
    const text = word.current;
    if (!nav || !item || !text || !label) return;
    const measure = () => {
      if (!nav.clientWidth) return;
      const w = Math.min(Math.max(1, nav.clientWidth - 8), Math.ceil(text.scrollWidth) + 24);
      const x = Math.max(
        4,
        Math.min(item.offsetLeft + item.offsetWidth / 2 - w / 2, nav.clientWidth - w - 4),
      );
      setPlace((prior) => (prior?.x === x && prior.w === w ? prior : { x, w }));
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(nav);
    observer.observe(text);
    return () => observer.disconnect();
  }, [bar, safeLast, label]);

  useLayoutEffect(() => {
    if (!place || ready) return;
    const id = requestAnimationFrame(() => setReady(true));
    return () => cancelAnimationFrame(id);
  }, [place, ready]);

  return label ? (
    <span
      className="gdock-tip"
      aria-hidden="true"
      data-on={at !== null && place !== null}
      data-ready={ready || undefined}
      style={place ? { width: place.w, transform: `translateX(${place.x}px)` } : undefined}
    >
      <span ref={word}>{label}</span>
    </span>
  ) : null;
}
