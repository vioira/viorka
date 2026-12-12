import { useEffect, useRef, useState } from 'react';
import { readAgentUpdate } from '@/api/agent-updates';
import type { TaskRecord } from '@/api/tasks';
import { useRealtimeConnection, useServerEvent } from '@/hooks/realtime';
import { useToastFeedback } from '@/hooks/use-toast-feedback';

type Check = { task: TaskRecord; signal: AbortSignal; reason: string };

async function checkUpdate(task: TaskRecord, signal: AbortSignal) {
  const status = await readAgentUpdate(task.node_id, signal);
  if (status.online) return '管理连接在线，不能结束等待';
  if (status.active_task !== task.id) return '当前更新任务不匹配，请刷新详情';
  return '';
}

export function useUpdateEligibility(task: TaskRecord | null, admin: boolean, fresh: boolean) {
  const candidate =
    admin &&
    task?.operation === 'agent.update' &&
    task.attempt > 0 &&
    ['dispatched', 'accepted', 'running'].includes(task.state)
      ? task
      : null;
  const { connected, generation } = useRealtimeConnection();
  const [offline, setOffline] = useState(false);
  const [revision, setRevision] = useState(0);
  const [check, setCheck] = useState<Check>();
  const request = useRef<AbortController | null>(null);
  const [, report] = useToastFeedback('error');

  useServerEvent(
    (event) => {
      if (!candidate) return;
      if (event.type === 'change') {
        const { kind, node_id } = event.change;
        if ((kind !== 'node' && kind !== 'nodes') || (node_id && node_id !== candidate.node_id))
          return;
      } else if (event.type !== 'disconnected' && event.type !== 'ready') return;
      request.current?.abort();
      setCheck(undefined);
      setRevision((n) => n + 1);
    },
    candidate
      ? [
          { kind: 'node', node_id: candidate.node_id },
          { kind: 'nodes', node_id: candidate.node_id },
        ]
      : [],
  );

  useEffect(() => {
    if (!candidate) return;
    const disconnect = () => {
      request.current?.abort();
      setCheck(undefined);
      setOffline(true);
    };
    const reconnect = () => setOffline(false);
    if (!navigator.onLine) disconnect();
    window.addEventListener('offline', disconnect);
    window.addEventListener('online', reconnect);
    return () => {
      window.removeEventListener('offline', disconnect);
      window.removeEventListener('online', reconnect);
    };
  }, [candidate]);

  useEffect(() => {
    void generation;
    void revision;
    if (!candidate || !connected || offline || !fresh || !navigator.onLine) return;
    const controller = new AbortController();
    request.current = controller;
    const { signal } = controller;
    let timer: ReturnType<typeof setTimeout>;
    const verify = async () => {
      const remaining = Date.parse(candidate.deadline_at) - Date.now();
      if (remaining > 0) {
        setCheck({ task: candidate, signal, reason: '尚未超过更新截止时间' });
        timer = setTimeout(verify, Math.min(remaining, 2_147_483_647));
        return;
      }
      try {
        const reason = await checkUpdate(candidate, signal);
        if (signal.aborted) return;
        setCheck({ task: candidate, signal, reason });
        report('');
      } catch {
        if (!signal.aborted) {
          setCheck({ task: candidate, signal, reason: '管理连接状态未知，请刷新详情' });
          report('无法核对更新任务，请刷新详情。');
        }
      }
    };
    void verify();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [candidate, connected, generation, offline, fresh, revision, report]);

  const reason =
    !connected || offline
      ? '浏览器已断线，等待重连'
      : !fresh || !check || check.task !== candidate || check.signal.aborted
        ? '尚未核对更新状态'
        : check.reason;

  // Changes may have been missed while push was disabled or the dialog was open.
  async function confirm() {
    if (
      !candidate ||
      reason ||
      !check ||
      check.signal.aborted ||
      !navigator.onLine ||
      Date.parse(candidate.deadline_at) > Date.now()
    )
      return false;
    const next = await checkUpdate(candidate, check.signal);
    if (check.signal.aborted || !navigator.onLine) return false;
    setCheck({ ...check, reason: next });
    return !next;
  }
  return { candidate, reason, confirm };
}
