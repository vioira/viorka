import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { ApiError } from '@/api/client';
import { type MonitoringSnapshot, newerMonitoring } from '@/api/monitoring';
import { getNode, getNodeMetrics, type NodeRecord } from '@/api/nodes';
import { useRealtimeConnection, useServerEvent } from '@/hooks/realtime';
import { useNodeSnapshots } from '@/hooks/session-snapshots-context';
import { useSharedClock } from '@/hooks/use-clock';
import { useLiveMetrics } from '@/hooks/use-live-metrics';
import { useToastFeedback } from '@/hooks/use-toast-feedback';

export function useNode(id: string, viewForNode: (node: NodeRecord | null) => string) {
  const snapshots = useNodeSnapshots();
  const seed = useMemo(
    () => ({
      node: snapshots.detail(id) ?? null,
      metrics: snapshots.overviewMetrics(id),
      version: snapshots.version,
    }),
    [snapshots, id],
  );
  const [node, setNode] = useState<NodeRecord | null>(seed.node);
  const [loading, setLoading] = useState(true);
  const [nodeId, setNodeId] = useState(id);
  const [missing, setMissing] = useState(false);
  const now = useSharedClock(5000);
  const view = viewForNode(nodeId === id ? node : seed.node);
  const metrics = useLiveMetrics(view ? `node=${encodeURIComponent(id)}&view=${view}` : '');
  const connection = useRealtimeConnection();
  const readGeneration = useRef<number | null>(null);
  const inFlight = useRef<Promise<void> | null>(null);
  const dirty = useRef(false);
  const patch = useRef<NodeRecord | null>(null);
  const request = useRef<AbortController | null>(null);
  const [, report] = useToastFeedback('error');
  const refresh = useCallback(
    (background = false, invalidate = false): Promise<void> => {
      if (inFlight.current) {
        if (invalidate) dirty.current = true;
        return inFlight.current;
      }
      const controller = new AbortController();
      request.current = controller;
      if (!background) setLoading(true);
      const pending = (async () => {
        try {
          do {
            dirty.current = false;
            patch.current = null;
            const version = snapshots.version;
            const result = await getNode(id, controller.signal);
            if (controller.signal.aborted) return;
            if (version !== snapshots.version) {
              dirty.current = true;
              continue;
            }
            const detail = patch.current ?? result;
            if (!dirty.current) snapshots.saveDetail(detail, version);
            // Detail reads are serialized. The latest read may legitimately
            // have no sampling history after a restart or re-enrollment.
            setNode({ ...detail, monitoring: result.monitoring });
            setMissing(false);
            report('');
          } while (dirty.current && !controller.signal.aborted);
        } catch (cause) {
          if (!controller.signal.aborted) {
            readGeneration.current = null;
            if (
              cause instanceof ApiError &&
              (cause.status === 401 || cause.status === 403 || cause.status === 404)
            ) {
              snapshots.clear();
              setMissing(cause.status === 404);
              setNode(null);
            }
            report(cause instanceof Error ? cause.message : '无法读取节点详情，请刷新重试。');
          }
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
    [id, report, snapshots],
  );
  // Reset the resource before rendering children, without remounting the page shell.
  if (nodeId !== id) {
    setNodeId(id);
    setNode(seed.node);
    setMissing(false);
    setLoading(true);
  }
  useEffect(() => {
    void id; // Each node owns its in-flight detail request.
    return () => {
      readGeneration.current = null;
      request.current?.abort();
      request.current = null;
      inFlight.current = null;
      patch.current = null;
      dirty.current = false;
    };
  }, [id]);
  useServerEvent(
    (event) => {
      if (event.type !== 'change') return;
      if (event.change.kind === 'nodes' && (!event.change.node_id || event.change.node_id === id)) {
        snapshots.clear();
        void refresh(true, true);
      }
      if (event.change.kind === 'node' && event.change.node?.id === id) {
        patch.current = event.change.node;
        const update = event.change.node;
        snapshots.saveDetail(update, snapshots.version);
        setNode((previous) => ({ ...update, monitoring: previous?.monitoring }));
        setMissing(false);
      }
    },
    [
      { kind: 'node', node_id: id },
      { kind: 'nodes', node_id: id },
    ],
  );
  const { initialized, enabled, generation } = connection;
  useEffect(() => {
    if (!initialized) return;
    // Requests queued before the first ready frame already belong to generation 1.
    const target = generation || 1;
    if (readGeneration.current === target) return;
    const read = () => {
      readGeneration.current = target;
      void refresh(true, generation > 1);
    };
    if (!enabled || generation > 0) return read();
    const timer = setTimeout(read, 3000);
    return () => clearTimeout(timer);
  }, [initialized, enabled, generation, refresh]);
  const {
    latest: samples,
    syncing,
    syncSnapshot,
  } = useSnapshot(id, generation, node?.monitoring, metrics.items[id]);
  // A heartbeat or disconnect can arrive with the same or an earlier
  // telemetry watermark. Disabled subscriptions retain their old frame.
  const frame = metrics.items[id];
  const latest =
    view === 'health' ? (enabled && frame?.agent_health ? frame : node?.monitoring) : samples;
  const resolvedNode = useMemo(
    () =>
      node
        ? {
            ...node,
            monitoring: latest
              ? { ...latest, stale: latest.stale || (!latest.telemetry && node.state !== 'online') }
              : undefined,
          }
        : null,
    [node, latest],
  );
  const metricsRefresh = metrics.refresh;
  const refreshAll = useCallback(
    (background = false) => {
      if (!background) metricsRefresh();
      return refresh(background, true);
    },
    [metricsRefresh, refresh],
  );
  return {
    node: resolvedNode,
    // Even a snapshot with no samples is authoritative after a reset.
    initialMetrics: !latest && seed.version === snapshots.version ? seed.metrics : undefined,
    metrics,
    syncing,
    syncSnapshot,
    loading,
    missing,
    now,
    refresh: refreshAll,
  };
}

function useSnapshot(
  id: string,
  generation: number,
  detail?: MonitoringSnapshot,
  stream?: MonitoringSnapshot,
) {
  const request = useRef<AbortController | null>(null);
  const [syncing, setSyncing] = useState(false);
  const [manual, setManual] = useState<{
    id: string;
    snapshot: MonitoringSnapshot;
    detailAtStart?: MonitoringSnapshot;
    streamAtStart?: MonitoringSnapshot;
  }>();
  const [, report] = useToastFeedback('error');
  useEffect(() => {
    void id;
    void generation;
    setSyncing(false);
    return () => {
      request.current?.abort();
      request.current = null;
    };
  }, [id, generation]);

  const syncSnapshot = async () => {
    if (request.current) return;
    const controller = new AbortController();
    request.current = controller;
    setSyncing(true);
    try {
      const snapshot = await getNodeMetrics(id, controller.signal);
      if (request.current !== controller) return;
      setManual((previous) =>
        previous?.id === id && newerMonitoring(snapshot, previous.snapshot) !== snapshot
          ? previous
          : { id, snapshot, detailAtStart: detail, streamAtStart: stream },
      );
      report('');
    } catch {
      if (!controller.signal.aborted) report('无法读取监控快照，请重新同步。');
    } finally {
      if (request.current === controller) {
        request.current = null;
        setSyncing(false);
      }
    }
  };

  // A reconnect or a live frame can change reporting state without a new sample.
  // On ties only let the manual read supersede data already present at the click.
  const latest = useMemo(() => {
    const snapshot = manual?.id === id ? manual.snapshot : undefined;
    const rest =
      detail === manual?.detailAtStart
        ? newerMonitoring(snapshot, detail)
        : newerMonitoring(detail, snapshot);
    const result =
      stream === manual?.streamAtStart
        ? newerMonitoring(rest, stream)
        : newerMonitoring(stream, rest);
    return result && !result.metric_trends && stream?.metric_trends
      ? { ...result, metric_trends: stream.metric_trends }
      : result;
  }, [id, manual, detail, stream]);
  return { latest, syncing, syncSnapshot };
}
