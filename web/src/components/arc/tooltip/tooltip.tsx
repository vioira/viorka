'use client';

import * as TooltipPrimitive from '@radix-ui/react-tooltip';
import { AnimatePresence, motion, useReducedMotion } from 'motion/react';
import type { ReactElement, ReactNode } from 'react';
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from 'react';
import { motionTokens } from '../lib/motion-tokens';
import styles from './tooltip.module.css';

export interface TooltipProps {
  content: ReactNode;
  contentClassName?: string;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  openOnClick?: boolean;
  anchorOffset?: number;
  children: ReactElement;
  side?: 'top' | 'bottom' | 'left' | 'right';
  sideOffset?: number;
}

const DELAY = 250;
const SKIP_WINDOW = 300;

const TooltipProviderContext = createContext(false);

export function TooltipProvider({ children }: { children: ReactNode }) {
  return (
    <TooltipProviderContext.Provider value={true}>
      <TooltipPrimitive.Provider delayDuration={DELAY} skipDelayDuration={SKIP_WINDOW}>
        {children}
      </TooltipPrimitive.Provider>
    </TooltipProviderContext.Provider>
  );
}

/* Lightweight warmth tracker without global React re-render broadcasts:
   Radix TooltipProvider natively handles skipDelayDuration; we only read this
   synchronously on open to set data-instant for the active tooltip bubble. */
let warm = false;
let openCount = 0;
let coolTimer = 0;
const warmth = {
  get: () => warm,
  opened() {
    openCount += 1;
    window.clearTimeout(coolTimer);
    warm = true;
  },
  closed() {
    openCount = Math.max(0, openCount - 1);
    if (openCount) return;
    window.clearTimeout(coolTimer);
    coolTimer = window.setTimeout(() => {
      warm = false;
    }, SKIP_WINDOW);
  },
};

/** String content crossfades when it changes while open, and the bubble springs to the new text size. */
function TooltipText({ text }: { text: string }) {
  const reduced = useReducedMotion();
  const measure = useRef<HTMLSpanElement>(null);
  const measured = useRef<string | null>(null);
  const [size, setSize] = useState<{ width: number; height: number; animate: boolean } | null>(
    null,
  );
  useLayoutEffect(() => {
    const node = measure.current;
    if (!node) return;
    const observer = new ResizeObserver(([entry]) => {
      if (!entry) return;
      const box = entry.borderBoxSize?.[0];
      const current = node.textContent;
      const animate = measured.current !== null && measured.current !== current;
      measured.current = current;
      setSize({
        width: Math.ceil(box?.inlineSize ?? node.offsetWidth),
        height: Math.ceil(box?.blockSize ?? node.offsetHeight),
        animate,
      });
    });
    observer.observe(node);
    return () => observer.disconnect();
  }, []);
  return (
    <motion.span
      className={styles.text}
      initial={false}
      animate={size ? { width: size.width, height: size.height } : undefined}
      transition={size?.animate && !reduced ? motionTokens.spring.morph : { duration: 0 }}
    >
      <span ref={measure} className={styles.measure} aria-hidden="true">
        {text}
      </span>
      <AnimatePresence mode="popLayout" initial={false}>
        <motion.span
          key={text}
          className={styles.line}
          initial={
            reduced
              ? false
              : { opacity: 0, y: '0.3em', filter: `blur(${motionTokens.blur.soft}px)` }
          }
          animate={{ opacity: 1, y: 0, filter: 'blur(0px)' }}
          exit={
            reduced
              ? { opacity: 0, transition: { duration: 0 } }
              : {
                  opacity: 0,
                  y: '-0.3em',
                  filter: `blur(${motionTokens.blur.subtle}px)`,
                  transition: {
                    duration: motionTokens.duration.instant,
                    ease: [...motionTokens.ease.standard],
                  },
                }
          }
          transition={{
            duration: motionTokens.duration.standard,
            ease: [...motionTokens.ease.enter],
          }}
        >
          {text}
        </motion.span>
      </AnimatePresence>
    </motion.span>
  );
}

export function Tooltip({
  content,
  contentClassName = '',
  children,
  side = 'top',
  sideOffset = 8,
  open: openProp,
  onOpenChange,
  openOnClick = false,
  anchorOffset,
}: TooltipProps) {
  const insideProvider = useContext(TooltipProviderContext);
  // Controlled so the instant flag lands in the same render that mounts the content (Radix reports uncontrolled changes a frame late).
  const [internalOpen, setInternalOpen] = useState(false);
  const open = openProp ?? internalOpen;
  function setOpen(next: boolean) {
    if (openProp === undefined) setInternalOpen(next);
    onOpenChange?.(next);
  }
  const [instant, setInstant] = useState(false);
  const [contentWidth, setContentWidth] = useState(0);
  // The portal can mount after the trigger's layout effect. Measure when the
  // bubble attaches, then only when its size changes as the reading moves.
  const measureContent = useCallback((node: HTMLDivElement | null) => {
    if (!node) return;
    const measure = () => setContentWidth(node.offsetWidth);
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(node);
    return () => observer.disconnect();
  }, []);
  useEffect(() => {
    if (!open) return;
    warmth.opened();
    return warmth.closed;
  }, [open]);

  const root = (
    <TooltipPrimitive.Root
      open={open}
      onOpenChange={(next) => {
        if (next) setInstant(warmth.get());
        setOpen(next);
      }}
    >
      <TooltipPrimitive.Trigger
        asChild
        onClick={
          openOnClick
            ? (event) => {
                event.preventDefault();
                setInstant(true);
                setOpen(!open);
              }
            : undefined
        }
      >
        {children}
      </TooltipPrimitive.Trigger>
      <TooltipPrimitive.Portal>
        <TooltipPrimitive.Content
          ref={anchorOffset === undefined ? undefined : measureContent}
          className={`${styles.tooltip} ${contentClassName}`}
          data-instant={instant || undefined}
          side={side}
          sideOffset={sideOffset}
          align={anchorOffset === undefined ? 'center' : 'start'}
          alignOffset={anchorOffset === undefined ? 0 : anchorOffset - contentWidth / 2}
          collisionPadding={12}
        >
          {typeof content === 'string' || typeof content === 'number' ? (
            <TooltipText text={String(content)} />
          ) : (
            content
          )}
        </TooltipPrimitive.Content>
      </TooltipPrimitive.Portal>
    </TooltipPrimitive.Root>
  );

  if (insideProvider) return root;
  return (
    <TooltipPrimitive.Provider delayDuration={DELAY} skipDelayDuration={SKIP_WINDOW}>
      {root}
    </TooltipPrimitive.Provider>
  );
}

export default Tooltip;
