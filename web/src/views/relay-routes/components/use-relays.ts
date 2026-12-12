import { useCallback, useEffect, useRef, useState } from 'react';
import { ApiError } from '@/api/client';
import type { EngineSummary } from '@/api/engines';
import {
  getRelay,
  listAllRelays,
  listRelays,
  type RelayQuery,
  type RelayRoute,
  type RelaySummary,
} from '@/api/relays';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { useRealtimeConnection, useServerEvent } from '@/hooks/realtime';

export {
  endpointText,
  localTime,
  needsRelayPublication,
  reasonLabel,
  relayStatusLabel,
} from '@/components/proxy/relay-meta';

function useRelayRead<T>(
  load: (signal: AbortSignal) => Promise<T>,
  enabled: boolean,
  title: string,
  onInvalidate?: () => void,
) {
  const [data, setData] = useState<T | null>(null);
  const [busy, setBusy] = useState(false);
  const req = useRef<AbortController | null>(null);
  const { connected } = useRealtimeConnection();
  const initialReady = useRef(!connected);
  const { toast } = useToastStack();
  const reload = useCallback(async () => {
    if (!enabled) return;
    req.current?.abort();
    const controller = new AbortController();
    req.current = controller;
    setBusy(true);
    try {
      const result = await load(controller.signal);
      if (!controller.signal.aborted) setData(result);
    } catch (error) {
      if (controller.signal.aborted) return;
      initialReady.current = false;
      if (error instanceof ApiError && [401, 403, 404].includes(error.status ?? 0)) setData(null);
      toast({
        id: title,
        type: 'error',
        title,
        description: error instanceof Error ? error.message : undefined,
      });
    } finally {
      if (!controller.signal.aborted) setBusy(false);
    }
  }, [load, enabled, title, toast]);
  // BrowserSocket queues initial reads and sends them after the subscription.
  // A connection lost before or after the first response requires a fresh read.
  useServerEvent(
    (event) => {
      if (event.type === 'disconnected') {
        initialReady.current = false;
        if (enabled) {
          req.current?.abort();
          setData(null);
          setBusy(false);
          onInvalidate?.();
        }
        return;
      }
      if (event.type === 'ready' && initialReady.current) {
        initialReady.current = false;
        return;
      }
      if (!enabled) return;
      if (
        event.type === 'ready' ||
        (event.type === 'change' && ['engines', 'recovery'].includes(event.change.kind))
      ) {
        if (event.type === 'ready') {
          onInvalidate?.();
          setData(null);
        }
        void reload();
      }
    },
    enabled
      ? [
          { kind: 'engines', all: true },
          { kind: 'recovery', all: true },
        ]
      : [],
  );
  useEffect(() => {
    setData(null);
    setBusy(enabled);
    void reload();
    return () => req.current?.abort();
  }, [reload, enabled]);
  return { data, busy, reload };
}

export function useRelays(query: RelayQuery, enabled = true, onInvalidate?: () => void) {
  const key = JSON.stringify(query);
  const read = useCallback((signal: AbortSignal) => listRelays(JSON.parse(key), signal), [key]);
  return useRelayRead(read, enabled, '未能读取中转线路', onInvalidate);
}

export function useNodeRelays(engines: EngineSummary[] | null, visible: boolean) {
  const key = JSON.stringify(engines?.map(({ id, name }) => ({ id, name })) ?? []);
  const read = useCallback(
    async (signal: AbortSignal) => {
      const scopes: Pick<EngineSummary, 'name' | 'id'>[] = JSON.parse(key);
      const routes = new Map<string, RelaySummary>();
      for (const scope of scopes) {
        const items =
          scope.name === 'realm'
            ? await listAllRelays(undefined, undefined, signal, scope.id)
            : await listAllRelays(scope.id, undefined, signal);
        for (const item of items) routes.set(item.id, item);
      }
      return [...routes.values()];
    },
    [key],
  );
  return useRelayRead(read, visible && engines !== null, '未能读取节点关联线路');
}

export function useRelayDetail(id: string | null) {
  const read = useCallback((signal: AbortSignal) => getRelay(id ?? '', signal), [id]);
  const result = useRelayRead<RelayRoute>(
    read,
    !!id && /^[A-Za-z0-9_-]{1,64}$/.test(id),
    '未能读取线路诊断',
  );
  return { ...result, data: result.data?.id === id ? result.data : null };
}
