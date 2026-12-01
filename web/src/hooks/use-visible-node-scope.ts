import { useCallback, useRef, useState } from 'react';

// A shared observer tracks only mounted cards. React removes refs when a filter,
// folded group or route hides a card, even before another intersection callback.
export function observeNodeCards(onChange: (scope: string) => void) {
  const cards = new Map<Element, string>();
  const visible = new Set<Element>();
  let timer: ReturnType<typeof setTimeout> | undefined;
  let observer: IntersectionObserver | undefined;
  const publish = () => {
    if (timer !== undefined) return;
    timer = setTimeout(() => {
      timer = undefined;
      const ids = new Set<string>();
      for (const card of visible) {
        const id = cards.get(card);
        if (id) ids.add(id);
      }
      const query = new URLSearchParams();
      for (const id of Array.from(ids).sort()) query.append('id', id);
      onChange(query.toString());
    }, 100);
  };
  return (card: HTMLElement | null) => {
    if (!card?.dataset.nodeId) return;
    cards.set(card, card.dataset.nodeId);
    if (typeof IntersectionObserver === 'undefined') {
      visible.add(card);
      publish();
    } else {
      observer ??= new IntersectionObserver((entries) => {
        for (const entry of entries) {
          if (!cards.has(entry.target)) continue;
          if (entry.isIntersecting) visible.add(entry.target);
          else visible.delete(entry.target);
        }
        publish();
      });
      observer.observe(card);
    }
    return () => {
      observer?.unobserve(card);
      cards.delete(card);
      if (visible.delete(card)) publish();
      if (cards.size === 0) {
        observer?.disconnect();
        observer = undefined;
        if (timer !== undefined) clearTimeout(timer);
        timer = undefined;
        onChange('');
      }
    };
  };
}

export function useVisibleNodeScope() {
  const [scope, setScope] = useState('');
  const tracker = useRef<ReturnType<typeof observeNodeCards> | null>(null);
  const observe = useCallback((card: HTMLElement | null) => {
    tracker.current ??= observeNodeCards(setScope);
    return tracker.current(card);
  }, []);
  return { scope, observe };
}
