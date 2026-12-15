import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { ApiError } from '@/api/client';
import type { MetricSummary } from '@/api/metric-summary';
import { listAllNodes, listNodes, type NodeListItem, type NodeRecord } from '@/api/nodes';
import { useRealtimeConnection, useServerEvent } from '@/hooks/realtime';
import { useNodeSnapshots } from '@/hooks/session-snapshots-context';
import { useListMetrics } from '@/hooks/use-live-metrics';
import { useToastFeedback } from '@/hooks/use-toast-feedback';

import { useVisibleNodeScope } from './use-visible-node-scope';

export type ListedNode = NodeListItem;

// Fetch the full inventory for global sorting independently of the visible page size.
const INVENTORY_BATCH_SIZE = 100;

function applySummaries(nodes: NodeListItem[], items: Record<string, MetricSummary>) {
  let changed = false;
  const result = nodes.map((node) => {
    const summary = items[node.id];
    if (
      !summary ||
      summary === node.metrics ||
      (node.metrics && Date.parse(summary.received_at) < Date.parse(node.metrics.received_at))
    )
      return node;
    changed = true;
    return { ...node, metrics: summary };
  });
  return changed ? result : nodes;
}

function summaries(nodes: NodeListItem[]) {
  const items: Record<string, MetricSummary> = Object.create(null);
  for (const node of nodes) if (node.metrics) items[node.id] = node.metrics;
  return items;
}

export function useNodes(limit?: number, notificationId?: string) {
  const snapshots = useNodeSnapshots();
  const seed = useMemo(() => (limit ? undefined : snapshots.list()), [snapshots, limit]);
  const [nodes, setNodes] = useState<NodeListItem[]>(seed ?? []);
  const [loaded, setLoaded] = useState(!!seed);
  const [loading, setLoading] = useState(!seed);
  const [error, report] = useToastFeedback('error', notificationId);
  const connection = useRealtimeConnection();
  const request = useRef<AbortController | null>(null);
  const inFlight = useRef<Promise<void> | null>(null);
  const dirty = useRef(false);
  const patches = useRef(new Map<string, NodeRecord>());
  const { scope, observe } = useVisibleNodeScope();
  const live = useListMetrics(scope);
  const latest = useRef<Record<string, MetricSummary> | null>(null);
  latest.current ??= summaries(nodes);
  for (const [id, summary] of Object.entries(live.items)) {
    const prev = latest.current[id];
    if (!prev || Date.parse(summary.received_at) >= Date.parse(prev.received_at)) {
      latest.current[id] = summary;
    }
  }
  const mergedNodes = useMemo(() => {
    void live.items;
    return latest.current ? applySummaries(nodes, latest.current) : nodes;
  }, [nodes, live.items]);
  useEffect(() => {
    if (!limit && Object.keys(live.items).length) snapshots.applyMetrics(live.items);
  }, [live.items, limit, snapshots]);

  const load = useCallback(
    (background = false, invalidate = false): Promise<void> => {
      if (inFlight.current) {
        if (invalidate) dirty.current = true;
        return inFlight.current;
      }
      const controller = new AbortController();
      request.current = controller;
      if (!background) setLoading(true);
      report('');
      const pending = (async () => {
        try {
          do {
            dirty.current = false;
            patches.current.clear();
            const version = snapshots.version;
            const items = await (limit
              ? listNodes(1, controller.signal, limit).then((page) => page.items)
              : listAllNodes(controller.signal, true, INVENTORY_BATCH_SIZE));
            if (controller.signal.aborted) return;
            // A successful write can race a paginated read, even without a WS event.
            if (version !== snapshots.version) {
              dirty.current = true;
              continue;
            }
            const result = applySummaries(
              items.map((node) => {
                const patch = patches.current.get(node.id);
                return patch ? { ...patch, metrics: node.metrics } : node;
              }),
              latest.current ?? {},
            );
            latest.current = summaries(result);
            if (!limit && !dirty.current) snapshots.saveList(result, version);
            setNodes(result);
            setLoaded(true);
          } while (dirty.current && !controller.signal.aborted);
        } catch (cause) {
          if (controller.signal.aborted) return;
          if (cause instanceof ApiError && (cause.status === 401 || cause.status === 403)) {
            snapshots.clear();
            latest.current = {};
            setNodes([]);
            setLoaded(false);
          }
          report(cause instanceof Error ? cause.message : '无法读取节点，请刷新重试。');
        } finally {
          if (request.current === controller) {
            setLoading(false);
            request.current = null;
            inFlight.current = null;
          }
        }
      })();
      inFlight.current = pending;
      return pending;
    },
    [report, limit, snapshots],
  );
  useServerEvent(
    (event) => {
      if (event.type !== 'change') return;
      if (event.change.kind === 'nodes') {
        snapshots.clear();
        void load(true, true);
      } else if (event.change.kind === 'node' && event.change.node) {
        const patch = event.change.node;
        snapshots.saveDetail(patch, snapshots.version);
        if (request.current && patches.current.size < 1024) patches.current.set(patch.id, patch);
        setNodes((previous) =>
          previous.map((node) =>
            node.id === patch.id ? { ...patch, metrics: node.metrics } : node,
          ),
        );
      }
    },
    [
      { kind: 'nodes', all: true },
      limit && nodes.length
        ? { kind: 'node', through: nodes.at(-1)?.id }
        : { kind: 'node', all: true },
    ],
  );
  const { enabled, initialized, generation } = connection;
  // With push disabled, the initial REST read already covers the first ready.
  // An updates acknowledgement within that generation is not an invalidation.
  const readGeneration = generation || (enabled ? 0 : 1);
  useEffect(() => {
    if (!initialized) return;
    if (readGeneration > 0) {
      void load(true, true);
      return;
    }
    // A failed stream must not block the initial REST inventory indefinitely.
    const timer = setTimeout(() => void load(), 3000);
    return () => clearTimeout(timer);
  }, [initialized, readGeneration, load]);
  useEffect(
    () => () => {
      request.current?.abort();
      request.current = null;
      inFlight.current = null;
    },
    [],
  );
  const liveRefresh = live.refresh;
  const refresh = useCallback(() => {
    liveRefresh();
    return load();
  }, [liveRefresh, load]);
  const connected = connection.connected;
  const created = useCallback(
    () => (connected && enabled ? Promise.resolve() : load(true, true)),
    [connected, enabled, load],
  );

  return {
    observe,
    nodes: mergedNodes,
    loaded,
    loading,
    error,
    refresh,
    created,
  };
}
