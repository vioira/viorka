import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { ApiError } from '@/api/client';
import {
  acceptsMetricSummary,
  clearsMetricSummary,
  type MetricSummary,
  recordMetricClear,
} from '@/api/metric-summary';
import { listAllNodes, listNodes, type NodeListItem, type NodeRecord } from '@/api/nodes';
import { useRealtimeConnection, useServerEvent } from '@/hooks/realtime';
import { useNodeSnapshots } from '@/hooks/session-snapshots-context';
import { useListMetrics } from '@/hooks/use-live-metrics';
import { useToastFeedback } from '@/hooks/use-toast-feedback';

import { useVisibleNodeScope } from './use-visible-node-scope';

export type ListedNode = NodeListItem;

// Fetch the full inventory for global sorting independently of the visible page size.
const INVENTORY_BATCH_SIZE = 100;

type Summaries = Record<string, MetricSummary>;

function applySummaries(
  nodes: NodeListItem[],
  items: Summaries,
  projections?: WeakMap<NodeListItem, NodeListItem>,
  updates?: Summaries,
) {
  let result: NodeListItem[] | undefined;
  for (const [index, node] of nodes.entries()) {
    const summary = updates?.[node.id] ?? items[node.id];
    if (!summary || summary === node.metrics) continue;
    const previous = projections?.get(node);
    if (previous?.metrics === summary) {
      result ??= nodes.slice();
      result[index] = previous;
      continue;
    }
    if (!acceptsMetricSummary(node.metrics, summary)) continue;
    const projected = { ...node, metrics: summary };
    projections?.set(node, projected);
    result ??= nodes.slice();
    result[index] = projected;
  }
  return result ?? nodes;
}

function summaries(nodes: NodeListItem[]) {
  const items: Record<string, MetricSummary> = Object.create(null);
  for (const node of nodes) if (node.metrics) items[node.id] = node.metrics;
  return items;
}

export function useNodes(limit?: number, notificationId?: string) {
  const snapshots = useNodeSnapshots();
  const seed = useMemo(() => (limit ? undefined : snapshots.listState()), [snapshots, limit]);
  const [nodes, setNodes] = useState<NodeListItem[]>(seed?.nodes ?? []);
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
  const latest = useRef<Summaries | null>(null);
  latest.current ??= summaries(nodes);
  const previousFrame = useRef<Summaries>({});
  const clearedThrough = useRef(seed?.clearedThrough ?? new Map<string, number>());
  const projections = useMemo(() => new WeakMap<NodeListItem, NodeListItem>(), []);
  const { mergedNodes, updates } = useMemo(() => {
    const updates: Summaries = Object.create(null);
    const items = latest.current ?? {};
    // The stream retains unchanged entries. Do not replay an old clear
    // over a newer inventory just because another node has changed.
    for (const [id, sample] of Object.entries(live.items)) {
      if (
        sample !== previousFrame.current[id] &&
        acceptsMetricSummary(items[id], sample, clearedThrough.current.get(id))
      )
        updates[id] = sample;
    }
    return { mergedNodes: applySummaries(nodes, items, projections, updates), updates };
  }, [nodes, live.items, projections]);
  useEffect(() => {
    previousFrame.current = live.items;
    const items = latest.current;
    if (!items) return;
    for (const [id, sample] of Object.entries(updates)) {
      recordMetricClear(clearedThrough.current, id, items[id], sample);
      items[id] = sample;
    }
    if (!limit && Object.keys(updates).length) snapshots.applyMetrics(updates);
  }, [updates, live.items, limit, snapshots]);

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
            const atStart = { ...latest.current };
            const items = await (limit
              ? listNodes(1, controller.signal, limit).then((page) => page.items)
              : listAllNodes(controller.signal, true, INVENTORY_BATCH_SIZE));
            if (controller.signal.aborted) return;
            // A successful write can race a paginated read, even without a WS event.
            if (version !== snapshots.version) {
              dirty.current = true;
              continue;
            }
            // A read started before a clear cannot resurrect the sample.
            // A subsequent read may re-establish genuinely newer metrics.
            const current = latest.current ?? {};
            for (const item of items) {
              const previous = current[item.id];
              if (
                previous &&
                previous === atStart[item.id] &&
                clearsMetricSummary(previous) &&
                item.metrics &&
                acceptsMetricSummary(previous, item.metrics, clearedThrough.current.get(item.id))
              ) {
                delete current[item.id];
              }
            }
            const result = applySummaries(
              items.map((node) => {
                const patch = patches.current.get(node.id);
                return patch ? { ...patch, metrics: node.metrics } : node;
              }),
              current,
            );
            latest.current = summaries(result);
            for (const id of clearedThrough.current.keys()) {
              const item = latest.current[id];
              if (!item || !clearsMetricSummary(item)) clearedThrough.current.delete(id);
            }
            if (!limit && !dirty.current)
              snapshots.saveList(result, version, clearedThrough.current);
            setNodes(result);
            setLoaded(true);
          } while (dirty.current && !controller.signal.aborted);
        } catch (cause) {
          if (controller.signal.aborted) return;
          if (cause instanceof ApiError && (cause.status === 401 || cause.status === 403)) {
            snapshots.clear();
            latest.current = Object.create(null);
            clearedThrough.current.clear();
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
