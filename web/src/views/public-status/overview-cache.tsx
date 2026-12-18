import { useState } from 'react';
import { Outlet, useOutletContext } from 'react-router';
import type { StatusDirectoryNode, StatusPage } from '@/api/public-status';
import { SnapshotCache } from '@/hooks/snapshot-cache';

export type GridLayout = {
  key: string;
  width: number;
  height: number;
  cards: { id: string; deferredHeight: number }[];
};

// One public overview per mounted route group. Detail projections include extra
// probes and trend cursors, so they must never replace the overview.
export class OverviewCache {
  private readonly entries = new SnapshotCache<StatusPage>(1, 60_000);
  grid?: GridLayout;
  // Only the order already shown to the visitor survives, never the expiry dates.
  expiryOrder?: ReadonlyMap<string, number>;

  save(page: StatusPage) {
    const overview = {
      ...page,
      rates: { day: '', quotes: null },
      nodes: page.nodes.map((node) =>
        node.price == null && !node.currency && node.months == null && node.expires == null
          ? node
          : { ...node, price: null, currency: '', months: null, expires: null },
      ),
    };
    this.entries.write('overview', overview, this.entries.version);
  }

  read(nodeId?: string) {
    const page = this.entries.read('overview');
    if (!page) {
      this.grid = undefined;
      this.expiryOrder = undefined;
    }
    if (!page || !nodeId) return page;
    const node = page.nodes.find((n) => n.id === nodeId);
    return node && { ...page, nodes: [node] };
  }

  checkDirectory(directory: StatusDirectoryNode[]) {
    const page = this.read();
    if (!page) return;
    // A newer public directory can reveal a withdrawal while viewing a different node.
    if (
      page.nodes.length !== directory.length ||
      page.nodes.some((node, index) => {
        const current = directory[index];
        return (
          node.id !== current.id || node.alias !== current.alias || node.group !== current.group
        );
      })
    )
      this.clear();
  }

  clear() {
    this.grid = undefined;
    this.expiryOrder = undefined;
    this.entries.clear();
  }
}

export function PublicStatusLayout() {
  const [cache] = useState(() => new OverviewCache());
  return <Outlet context={cache} />;
}

export function useOverviewCache() {
  return useOutletContext<OverviewCache | null>();
}
