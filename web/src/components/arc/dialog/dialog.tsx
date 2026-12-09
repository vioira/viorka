"use client";

import * as DialogPrimitive from "@radix-ui/react-dialog";
import { createContext, useCallback, useContext, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { ComponentPropsWithoutRef, ReactNode } from "react";
import { AnimatePresence, motion, useReducedMotion } from "motion/react";
import type { Transition } from "motion/react";
import { X } from "lucide-react";
import { motionTokens } from "../lib/motion-tokens";
import styles from "./dialog.module.css";

/** Mirrors the open state so the content can stay mounted while it animates out, and retarget mid-flight if it is reopened or closed early. */
const OpenContext = createContext<boolean | null>(null);
const LayerContext = createContext<{ depth: number; register: () => () => void } | null>(null);

export function Dialog({ open: openProp, defaultOpen = false, onOpenChange, ...props }: ComponentPropsWithoutRef<typeof DialogPrimitive.Root>) {
  const [uncontrolled, setUncontrolled] = useState(defaultOpen);
  const open = openProp ?? uncontrolled;
  const setOpen = useCallback((next: boolean) => { if (openProp === undefined) setUncontrolled(next); onOpenChange?.(next); }, [openProp, onOpenChange]);
  return <OpenContext.Provider value={open}><DialogPrimitive.Root {...props} open={open} onOpenChange={setOpen}/></OpenContext.Provider>;
}

export const DialogTrigger = DialogPrimitive.Trigger;
export const DialogClose = DialogPrimitive.Close;

export interface DialogContentProps extends ComponentPropsWithoutRef<typeof DialogPrimitive.Content> {
  title: string;
  description?: string;
  children?: ReactNode;
  /** Dialog-level actions, pinned below the scrolling body and aligned right. */
  footer?: ReactNode;
  /** Viorka: render children directly without the default dialog header/body chrome while preserving accessible title semantics. */
  bare?: boolean;
  /** Viorka: anchor the modal near the top of the viewport (e.g. command palette) so dynamic height changes do not shift the top edge. */
  placement?: "center" | "top";
}

const fade: Transition = { duration: motionTokens.duration.instant };
const leave: Transition = { duration: motionTokens.duration.fast, ease: [...motionTokens.ease.standard] };

/** When the title or description changes while open, the new copy rises in and the old copy leaves upward. */
function SwapText({ text }: { text: string }) {
  const reduced = useReducedMotion();
  return <AnimatePresence mode="popLayout" initial={false}>
    <motion.span key={text} className={styles.swap} initial={reduced ? false : { opacity: 0, y: "0.3em", filter: `blur(${motionTokens.blur.soft}px)` }} animate={{ opacity: 1, y: 0, filter: "blur(0px)" }} exit={reduced ? { opacity: 0, transition: { duration: 0 } } : { opacity: 0, y: "-0.3em", filter: `blur(${motionTokens.blur.subtle}px)`, transition: { duration: motionTokens.duration.fast, ease: [...motionTokens.ease.standard] } }} transition={{ duration: motionTokens.duration.standard, ease: [...motionTokens.ease.enter] }}>{text}</motion.span>
  </AnimatePresence>;
}

export function DialogContent({ title, description, children, footer, bare = false, placement = "center", className, onPointerDownOutside, ...props }: DialogContentProps) {
  const open = useContext(OpenContext);
  const reduced = useReducedMotion();
  const parent = useContext(LayerContext);
  const [childCount, setChildCount] = useState(0);
  const register = useCallback(() => {
    setChildCount(count => count + 1);
    return () => setChildCount(count => count - 1);
  }, []);
  const depth = parent ? parent.depth + 1 : 0;
  const layer = useMemo(() => ({ depth, register }), [depth, register]);
  const covered = childCount > 0;
  useLayoutEffect(() => {
    if (open && parent) return parent.register();
  }, [open, parent]);
  // When the open state last changed. Radix waits for the click before treating a press as outside, and a press on the trigger
  // while the dialog leaves reopens it first, so that press must not close it again.
  const change = useRef({ open, at: 0 });
  useLayoutEffect(() => { change.current = { open, at: performance.now() }; }, [open]);
  const pressOutside: DialogContentProps["onPointerDownOutside"] = event => {
    onPointerDownOutside?.(event);
    if (open !== null && (!change.current.open || event.detail.originalEvent.timeStamp < change.current.at)) event.preventDefault();
  };
  const classes = [styles.content, className].filter(Boolean).join(" ");
  const inner = <LayerContext.Provider value={layer}>
    {bare ? <>
      <DialogPrimitive.Title className="sr-only">{title}</DialogPrimitive.Title>
      {description ? <DialogPrimitive.Description className="sr-only">{description}</DialogPrimitive.Description> : null}
      {children}
    </> : <>
      <div className={styles.header}><div><DialogPrimitive.Title className={styles.title}><SwapText text={title}/></DialogPrimitive.Title>{description ? <DialogPrimitive.Description className={styles.description}><SwapText text={description}/></DialogPrimitive.Description> : null}</div><DialogPrimitive.Close className={styles.close} aria-label="关闭弹窗"><X size={16} strokeWidth={1.75} aria-hidden="true"/></DialogPrimitive.Close></div>
      {children != null && <div className={styles.body}>{children}</div>}
      {footer != null && <div className={styles.footer}>{footer}</div>}
    </>}
  </LayerContext.Provider>;
  // Under a bare Radix root the open state is unknown here, so CSS keyframes keyed off data-state animate the layers instead.
  if (open === null) return <DialogPrimitive.Portal>
    <DialogPrimitive.Overlay className={`${styles.overlay} ${styles.keyframes}`}/>
    <DialogPrimitive.Content {...props} data-bare={bare || undefined} data-placement={placement !== "center" ? placement : undefined} onPointerDownOutside={pressOutside} className={`${classes} ${styles.keyframes}`}>{inner}</DialogPrimitive.Content>
  </DialogPrimitive.Portal>;
  // Nested overlays retain Radix scroll locking and outside-click handling, but add no paint or blur.
  // Each panel has its own stacking level; only the front panel accepts interaction.
  return <AnimatePresence>
    {open && <DialogPrimitive.Portal key="dialog" forceMount>
      <DialogPrimitive.Overlay forceMount asChild><motion.div className={styles.overlay} data-nested={depth > 0 || undefined} style={{ zIndex: 50 + depth * 2 }} initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0, transition: reduced ? fade : leave }} transition={reduced ? fade : { duration: motionTokens.duration.standard, ease: [...motionTokens.ease.enter] }} /></DialogPrimitive.Overlay>
      <DialogPrimitive.Content {...props} onPointerDownOutside={pressOutside} forceMount asChild><motion.div className={classes} data-bare={bare || undefined} data-placement={placement !== "center" ? placement : undefined} data-covered={covered || undefined} inert={covered || undefined} style={{ zIndex: 51 + depth * 2 }} initial={reduced ? { opacity: 0 } : { opacity: 0, y: 8, scale: 1 }} animate={{ opacity: covered ? "var(--dialog-parent-opacity)" : 1, y: covered && !reduced ? -8 : 0, scale: covered && !reduced ? .96 : 1 }} exit={reduced ? { opacity: 0, transition: fade } : { opacity: 0, y: 8, scale: 1, transition: leave }} transition={reduced ? fade : { duration: motionTokens.duration.standard, ease: [...motionTokens.ease.enter] }}>{inner}</motion.div></DialogPrimitive.Content>
    </DialogPrimitive.Portal>}
  </AnimatePresence>;
}
