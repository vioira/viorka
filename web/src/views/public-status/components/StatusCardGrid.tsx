import { useEffectEvent, useLayoutEffect, useRef, useState } from 'react';
import { useLocation, useNavigationType } from 'react-router';
import type { StatusNode } from '@/api/public-status';
import { restorationKey } from '@/router/scroll';
import { type GridLayout, useOverviewCache } from '../overview-cache';
import NodeCard from './NodeCard';
import { nodeGrid } from './overview-layout';

// Keep links available immediately. Start with the cards visible on departure
// and fill the nearest remaining charts in small batches between paints.
const cardsPerFrame = 4;

export function captureGrid(key: string, grid: HTMLDivElement): GridLayout {
  const height = window.innerHeight;
  const cards = Array.from(grid.children, (card) => {
    const rect = card.getBoundingClientRect();
    return {
      id: card.getAttribute('data-node-id') ?? '',
      deferredHeight: rect.bottom < -64 || rect.top > height + 64 ? rect.height : 0,
    };
  });
  return { key, width: window.innerWidth, height, cards };
}

export function matchesGrid(
  layout: GridLayout,
  key: string | undefined,
  nodes: Pick<StatusNode, 'id'>[],
) {
  return (
    layout.key === key &&
    layout.width === window.innerWidth &&
    layout.height === window.innerHeight &&
    layout.cards.length === nodes.length &&
    layout.cards.every((card, i) => card.id === nodes[i].id)
  );
}

export function nextGridFrame(layout: GridLayout, grid: HTMLDivElement, syncing: boolean) {
  const pending = layout.cards.flatMap((card, index) => {
    if (!card.deferredHeight) return [];
    const { top, bottom } = grid.children[index].getBoundingClientRect();
    return [{ index, distance: Math.max(-bottom, top - window.innerHeight, 0) }];
  });
  if (pending.length <= cardsPerFrame) return;
  pending.sort((a, b) => a.distance - b.distance);
  // Don't build distant charts from the old data just to update them again
  // on the first snapshot. Scrolling brings a new batch into range.
  if (syncing && pending[0].distance > window.innerHeight) return layout;
  const cards = layout.cards.slice();
  for (const { index } of pending.slice(0, cardsPerFrame))
    cards[index] = { id: cards[index].id, deferredHeight: 0 };
  return { ...layout, cards };
}

export default function StatusCardGrid({
  nodes,
  showBilling,
  now,
  snapshotAt,
  preview,
  cached,
  syncing,
}: {
  nodes: StatusNode[];
  showBilling: boolean | 'pending';
  now: number;
  snapshotAt: string;
  preview: boolean;
  cached: boolean;
  syncing: boolean;
}) {
  const cache = useOverviewCache();
  const location = useLocation();
  const key = restorationKey(location, useNavigationType() === 'POP');
  const grid = useRef<HTMLDivElement | null>(null);
  // A filter changes the URL key in place. Measure once on departure,
  // using the last committed key rather than remeasuring on each keystroke.
  const rememberGrid = useEffectEvent((element: HTMLDivElement) => {
    if (!preview && cache?.read()) cache.grid = captureGrid(location.key, element);
  });
  useLayoutEffect(() => {
    const element = grid.current;
    if (element) return () => rememberGrid(element);
  }, []);

  const [layout, setLayout] = useState(() => (cached ? cache?.grid : undefined));
  const deferred = layout && matchesGrid(layout, key, nodes) ? layout : undefined;
  useLayoutEffect(() => {
    if (!layout) return;
    if (!deferred) {
      setLayout(undefined);
      return;
    }
    let frame: number;
    const reset = () => setLayout(undefined);
    const schedule = () => {
      frame = requestAnimationFrame(() => {
        if (!grid.current) return;
        const next = nextGridFrame(deferred, grid.current, syncing);
        if (next === deferred)
          window.addEventListener('scroll', schedule, { once: true, passive: true });
        else setLayout(next);
      });
    };
    schedule();
    window.addEventListener('resize', reset);
    return () => {
      window.removeEventListener('resize', reset);
      window.removeEventListener('scroll', schedule);
      cancelAnimationFrame(frame);
    };
  }, [layout, deferred, syncing]);

  return (
    <div className={nodeGrid} ref={grid}>
      {nodes.map((node, i) => (
        <NodeCard
          key={node.id}
          node={node}
          showBilling={showBilling}
          now={now}
          snapshotAt={snapshotAt}
          link={!preview}
          deferredHeight={deferred?.cards[i].deferredHeight || undefined}
        />
      ))}
    </div>
  );
}
