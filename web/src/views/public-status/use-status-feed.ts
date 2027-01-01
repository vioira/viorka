import { useCallback, useEffect, useLayoutEffect, useState } from 'react';
import { isMetricTrends } from '@/api/metric-trends';
import {
  applyStatusDelta,
  readStatus,
  reconcileStatusSnapshot,
  type StatusDelta,
  type StatusPage,
  statusAccessLost,
} from '@/api/public-status';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import { useOverviewCache } from './overview-cache';
import { observeStatusVisibility } from './status-visibility';

// The keyed view owns exactly one stream. Only the display snapshot survives
// a route change, never the connection state or a delta baseline.
export function useStatusFeed(nodeId: string | undefined, summary: boolean) {
  const cache = useOverviewCache();
  const [page, setPage] = useState<StatusPage | null>(() => cache?.read(nodeId) ?? null);
  const [cached, setCached] = useState(Boolean(page));
  const [absent, setAbsent] = useState(false);
  const [loading, setLoading] = useState(true);
  const [generation, setGeneration] = useState(0);
  const [now, setNow] = useState(() => Date.now());
  const [streamConnected, setStreamConnected] = useState(false);
  const [, error] = useToastFeedback('error', 'status-page');

  useLayoutEffect(() => {
    if (page && !nodeId && !cached) cache?.save(page);
  }, [cache, page, nodeId, cached]);

  function refreshStatus() {
    error('');
    setGeneration((value) => value + 1);
  }

  const revokeExtendedHistory = useCallback(() => {
    setPage((current) =>
      current?.extended_history ? { ...current, extended_history: false } : current,
    );
  }, []);

  // biome-ignore lint/correctness/useExhaustiveDependencies: The refresh counter restarts the request and cancels its predecessor.
  useEffect(() => {
    let terminal = false;
    return observeStatusVisibility(() => {
      setNow(Date.now());
      const clock = window.setInterval(() => setNow(Date.now()), 5000);
      if (terminal) return () => window.clearInterval(clock);
      const c = new AbortController();
      const stream = new EventSource(
        nodeId
          ? `/api/v1/status/events?${new URLSearchParams({ node: nodeId, ...(summary ? { view: 'summary' } : {}) })}`
          : '/api/v1/status/events',
      );
      let received = false;
      let hasBaseline = false;
      let fallbackRequested = false;
      const inactive = () => c.signal.aborted || terminal;
      const revoke = (absent: boolean) => {
        terminal = true;
        stream.close();
        cache?.clear();
        setAbsent(absent);
        setPage(null);
        setCached(false);
        setLoading(false);
        setStreamConnected(false);
      };
      const apply = (snapshot: StatusPage, fromStream: boolean) => {
        if (
          !Array.isArray(snapshot.nodes) ||
          (nodeId &&
            (snapshot.nodes.length !== 1 ||
              snapshot.nodes[0].id !== nodeId ||
              (snapshot.nodes[0].metric_trends &&
                !isMetricTrends(snapshot.nodes[0].metric_trends))))
        )
          throw new Error('状态数据无法读取，请刷新。');
        setPage((previous) => (nodeId ? snapshot : reconcileStatusSnapshot(previous, snapshot)));
        setCached(false);
        setAbsent(false);
        setNow(Date.now());
        setLoading(false);
        setStreamConnected(fromStream && snapshot.live);
        if (fromStream || !snapshot.live) error('');
        if (!snapshot.live) {
          terminal = true;
          stream.close();
        }
      };
      setLoading(true);
      setStreamConnected(false);
      stream.addEventListener('withdrawn', () => {
        if (inactive()) return;
        revoke(true);
        error('');
      });
      stream.addEventListener('snapshot', (e: MessageEvent<string>) => {
        if (inactive()) return;
        try {
          apply(JSON.parse(e.data), true);
          received = true;
          hasBaseline = true;
        } catch {
          hasBaseline = false;
          setStreamConnected(false);
          setLoading(false);
          error('状态数据无法读取，请刷新。');
        }
      });
      stream.addEventListener('delta', (e: MessageEvent<string>) => {
        if (inactive() || !hasBaseline) return;
        try {
          const delta: StatusDelta = JSON.parse(e.data);
          if (
            nodeId &&
            Object.entries(delta.nodes ?? {}).some(
              ([id, patch]) =>
                id !== nodeId || (patch.metric_trends && !isMetricTrends(patch.metric_trends)),
            )
          )
            throw new Error('invalid delta');
          setPage((previous) => previous && applyStatusDelta(previous, delta));
          setNow(Date.now());
        } catch {
          error('状态数据无法读取，请刷新。');
        }
      });
      stream.onerror = async () => {
        if (inactive()) return;
        hasBaseline = false;
        setStreamConnected(false);
        const reconnecting = stream.readyState !== EventSource.CLOSED;
        error(reconnecting ? '实时连接中断，正在重新连接。' : '实时连接已关闭，请刷新状态。');
        if (received || fallbackRequested) return;
        fallbackRequested = true;
        try {
          const snapshot = await readStatus(c.signal, nodeId);
          if (!received && !inactive()) apply(snapshot, false);
        } catch (e) {
          if (received || inactive()) return;
          if (statusAccessLost(e)) {
            revoke(e.status === 404);
            error(e.status === 404 ? '' : e.message);
          } else {
            error(e instanceof Error ? e.message : '状态页读取失败。');
          }
        } finally {
          if (!inactive()) setLoading(false);
        }
      };
      return () => {
        setStreamConnected(false);
        c.abort();
        stream.close();
        window.clearInterval(clock);
      };
    });
  }, [generation, error, nodeId, summary, cache]);

  return {
    page,
    cached,
    absent,
    loading,
    now,
    streamConnected,
    refreshStatus,
    revokeExtendedHistory,
  };
}
