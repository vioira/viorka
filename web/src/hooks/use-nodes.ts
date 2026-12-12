import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { MetricSummary } from '@/api/metric-summary';
import { listAllNodes, listNodes, type NodeListItem, type NodeRecord } from '@/api/nodes';
import { useRealtimeConnection, useServerEvent } from '@/hooks/realtime';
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

export function useNodes(limit?: number, notificationId?: string) {
  const [nodes, setNodes] = useState<NodeListItem[]>([]);
  const [loaded, setLoaded] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, report] = useToastFeedback('error', notificationId);
  const connection = useRealtimeConnection();
  const request = useRef<AbortController | null>(null);
  const inFlight = useRef<Promise<void> | null>(null);
  const dirty = useRef(false);
  const patches = useRef(new Map<string, NodeRecord>());
  const { scope, observe } = useVisibleNodeScope();
  const live = useListMetrics(scope);
  const latest = useRef<Record<string, MetricSummary>>({});
  for (const [id, summary] of Object.entries(live.items)) {
    const prev = latest.current[id];
    if (!prev || Date.parse(summary.received_at) >= Date.parse(prev.received_at)) {
      latest.current[id] = summary;
    }
  }
  const mergedNodes = useMemo(() => {
    void live.items;
    return Object.keys(latest.current).length ? applySummaries(nodes, latest.current) : nodes;
  }, [nodes, live.items]);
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
            const items = await (limit
              ? listNodes(1, controller.signal, limit).then((page) => page.items)
              : listAllNodes(controller.signal, true, INVENTORY_BATCH_SIZE));
            if (controller.signal.aborted) return;
            setNodes(
              applySummaries(
                items.map((node) => {
                  const patch = patches.current.get(node.id);
                  return patch ? { ...patch, metrics: node.metrics } : node;
                }),
                latest.current,
              ),
            );
            setLoaded(true);
          } while (dirty.current && !controller.signal.aborted);
        } catch (cause) {
          if (!controller.signal.aborted)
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
    [report, limit],
  );
  const { enabled, initialized, generation } = connection;
  useEffect(() => {
    if (!initialized) return;
    if (!enabled || generation > 0) {
      void load(true, true);
      return;
    }
    // A failed stream must not block the initial REST inventory indefinitely.
    const timer = setTimeout(() => void load(), 3000);
    return () => clearTimeout(timer);
  }, [enabled, initialized, generation, load]);
  useEffect(
    () => () => {
      request.current?.abort();
      request.current = null;
      inFlight.current = null;
    },
    [],
  );
  useServerEvent(
    (event) => {
      if (event.type !== 'change') return;
      if (event.change.kind === 'nodes') {
        void load(true, true);
      } else if (event.change.kind === 'node' && event.change.node) {
        const patch = event.change.node;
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
      ...(nodes.length ? [{ kind: 'node', through: nodes.at(-1)?.id }] : []),
    ],
  );
  const liveRefresh = live.refresh;
  const refresh = useCallback(() => {
    liveRefresh();
    return load();
  }, [liveRefresh, load]);
  const connected = connection.connected;
  const created = useCallback(() => (connected ? Promise.resolve() : load()), [connected, load]);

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
