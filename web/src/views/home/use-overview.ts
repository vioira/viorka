import { useLayoutEffect, useState } from 'react';
import type { Overview, OverviewTraffic, TrafficRange } from '@/api/overview';
import { useBrowserSocket } from '@/hooks/realtime';
import { useSessionSnapshots } from '@/hooks/session-snapshots-context';
import { useSnapshot } from '@/hooks/use-snapshot';
import { useToastFeedback } from '@/hooks/use-toast-feedback';

export function useOverview(range: TrafficRange) {
  const socket = useBrowserSocket();
  const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  const cache = useSessionSnapshots();
  const key = JSON.stringify([range, timezone]);
  const stats = useSnapshot(cache.overview, key);
  const traffic = useSnapshot(cache.traffic, key);
  const { accept: applyStats, discardSource } = stats;
  const { accept: applyTraffic } = traffic;
  const revoked = stats.revoked || traffic.revoked;
  const [revision, setRevision] = useState(0);
  const [loading, setLoading] = useState(true);
  const [trafficLoading, setTrafficLoading] = useState(true);
  const [, report] = useToastFeedback('error', 'overview-stats');
  const [, reportTraffic] = useToastFeedback('error', 'overview-traffic');

  useLayoutEffect(() => {
    void revision;
    let statsTimer: ReturnType<typeof setTimeout>;
    let trafficTimer: ReturnType<typeof setTimeout>;
    const stop = () => {
      clearTimeout(statsTimer);
      clearTimeout(trafficTimer);
      setLoading(false);
      setTrafficLoading(false);
    };
    if (revoked) {
      stop();
      report('总览访问权限已变化，请刷新总览。');
      return;
    }
    const failStats = () => {
      discardSource();
      setLoading(false);
      report('无法读取总览统计，请刷新重试');
    };
    const failTraffic = () => {
      setTrafficLoading(false);
      reportTraffic('无法读取流量趋势，请刷新重试');
    };
    const unsubscribe = socket.subscribe(({ event, data }) => {
      switch (event) {
        case 'overview':
          clearTimeout(statsTimer);
          try {
            applyStats(data as Overview);
            setLoading(false);
            report('');
          } catch {
            failStats();
          }
          break;
        case 'overview_traffic':
          clearTimeout(trafficTimer);
          try {
            const result = data as OverviewTraffic;
            if (result.timezone !== timezone) return failTraffic();
            applyTraffic(result);
            setTrafficLoading(false);
            reportTraffic('');
          } catch {
            failTraffic();
          }
          break;
        case 'overview_error':
          clearTimeout(statsTimer);
          failStats();
          break;
        case 'overview_traffic_error':
          clearTimeout(trafficTimer);
          failTraffic();
          break;
        case 'disconnected':
        case 'closed':
          stop();
          break;
      }
    });
    const sync = () => {
      if (document.hidden) {
        stop();
        socket.clearOverview();
        return;
      }
      setLoading(true);
      setTrafficLoading(true);
      statsTimer = setTimeout(failStats, 12000);
      trafficTimer = setTimeout(failTraffic, 12000);
      socket.setOverview(range, timezone, true);
    };
    sync();
    document.addEventListener('visibilitychange', sync);
    return () => {
      clearTimeout(statsTimer);
      clearTimeout(trafficTimer);
      document.removeEventListener('visibilitychange', sync);
      unsubscribe();
      socket.clearOverview();
    };
  }, [
    range,
    timezone,
    socket,
    report,
    reportTraffic,
    applyStats,
    applyTraffic,
    discardSource,
    revoked,
    revision,
  ]);

  return {
    preview: !stats.current,
    overview: stats.current ?? stats.data,
    traffic: traffic.data,
    loading,
    trafficLoading,
    refresh: () => {
      stats.resume();
      traffic.resume();
      setRevision((n) => n + 1);
    },
  };
}
