import { Eye } from 'lucide-react';
import { useCallback, useEffect, useRef, useState } from 'react';
import { Link } from 'react-router';
import type { Session } from '@/api/auth';
import { applyNotificationDelta, parseNotificationEvent } from '@/api/notification-events';
import {
  listNotifications,
  markNotificationsRead,
  type Notification,
  setNotificationRead,
} from '@/api/settings';
import { Button } from '@/components/arc/button/button';
import { NotificationCenter } from '@/components/arc/notification-center/notification-center';
import EmptyStates from '@/components/empty-states';
import InitialSkeleton from '@/components/initial-skeleton';
import { useServerEvent } from '@/hooks/realtime';
import { useToastFeedback } from '@/hooks/use-toast-feedback';

const notificationDateTimeFormat = new Intl.DateTimeFormat('zh-CN', {
  year: 'numeric',
  month: 'numeric',
  day: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hour12: false,
});
const notificationTimeFormat = new Intl.DateTimeFormat('zh-CN', {
  hour: '2-digit',
  minute: '2-digit',
});

export default function Notifications({
  realtime,
  session,
}: {
  realtime: boolean;
  session: Session;
}) {
  const [open, setOpen] = useState(false);
  const [items, setItems] = useState<Notification[]>([]);
  const [, setError] = useToastFeedback('error');
  const [loaded, setLoaded] = useState(false);
  const [loading, setLoading] = useState(true);
  const synchronized = useRef(false);
  const fallback = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const updateVersion = useRef(0);
  const request = useRef<AbortController | null>(null);
  // Ignore in-flight WebSocket snapshots of a row while its write is being committed.
  const pending = useRef(new Set<string>());

  const refresh = useCallback(async () => {
    clearTimeout(fallback.current);
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    const version = ++updateVersion.current;
    setLoading(true);
    try {
      const response = await listNotifications(controller.signal);
      const value = parseNotificationEvent(response, true);
      if (version === updateVersion.current) {
        setItems(value.items);
        setLoaded(true);
        setError('');
      }
    } catch (e) {
      if (!controller.signal.aborted)
        setError(e instanceof Error ? e.message : '无法读取通知，请刷新通知重试。');
    } finally {
      if (request.current === controller) setLoading(false);
    }
  }, [setError]);

  useEffect(() => {
    synchronized.current = false;
    if (realtime) {
      setLoading(true);
      // Give the stream a bounded chance to deliver its authoritative snapshot.
      fallback.current = setTimeout(() => void refresh(), 3000);
    } else {
      void refresh();
    }
    return () => {
      clearTimeout(fallback.current);
      request.current?.abort();
    };
  }, [realtime, refresh]);

  useServerEvent((event) => {
    if (event.type === 'disconnected') {
      synchronized.current = false;
      return;
    }
    if (!realtime || (event.type !== 'snapshot' && event.type !== 'notifications')) return;
    const receive = (data: unknown, snapshot: boolean) => {
      try {
        const value = parseNotificationEvent(data, snapshot);
        if (snapshot) {
          synchronized.current = true;
          clearTimeout(fallback.current);
          request.current?.abort();
          setLoading(false);
        }
        updateVersion.current += 1;
        setItems((current) => {
          const next = applyNotificationDelta(snapshot ? [] : current, value);
          return next.map((item) =>
            pending.current.has(item.id)
              ? (current.find((old) => old.id === item.id) ?? item)
              : item,
          );
        });
        setLoaded(true);
        setError('');
      } catch {
        synchronized.current = false;
        setError('通知响应无效，请刷新通知重试。');
      }
    };
    receive(event.data, event.type === 'snapshot');
  });

  async function changeRead(id: string, read: boolean) {
    pending.current.add(id);
    ++updateVersion.current;
    try {
      await setNotificationRead(session, id, read);
      ++updateVersion.current;
      setItems((current) => current.map((item) => (item.id === id ? { ...item, read } : item)));
      setError('');
      return true;
    } catch (e) {
      setError(e instanceof Error ? e.message : '未能保存通知状态，请重试。');
      return false;
    } finally {
      pending.current.delete(id);
    }
  }

  async function markAllRead(ids: string[]) {
    if (ids.length === 0) return true;
    for (const id of ids) pending.current.add(id);
    ++updateVersion.current;
    try {
      await markNotificationsRead(session, ids);
      ++updateVersion.current;
      const selected = new Set(ids);
      setItems((current) =>
        current.map((item) => (selected.has(item.id) ? { ...item, read: true } : item)),
      );
      setError('');
      return true;
    } catch (e) {
      setError(e instanceof Error ? e.message : '未能批量标记已读，请刷新通知后重试。');
      return false;
    } finally {
      for (const id of ids) pending.current.delete(id);
    }
  }

  return (
    <NotificationCenter
      controlled
      open={open}
      renderEmpty={(view, showAll) =>
        !loaded && loading ? (
          <InitialSkeleton label="正在读取通知" lines={3} className="p-6" />
        ) : (
          <EmptyStates
            compact
            className="[@media(height<30rem)]:py-1! [@media(height<30rem)]:[&_img]:hidden"
            headingLevel={3}
            variant={!loaded ? 'unknown' : 'empty'}
            title={!loaded ? '通知尚未读取' : view === 'unread' ? '暂无未读通知' : '暂无通知'}
            action={
              loaded && view === 'unread' && items.length > 0 ? (
                <Button variant="secondary" onClick={showAll}>
                  <Eye size={16} aria-hidden="true" />
                  查看全部通知
                </Button>
              ) : undefined
            }
          />
        )
      }
      label="通知"
      busy={loading}
      status={!loaded ? (loading ? '正在读取通知…' : '通知尚未读取') : undefined}
      notifications={items.map((item) => ({
        id: item.id,
        title: item.title ?? '节点离线',
        description: `${item.message}\n${notificationDateTimeFormat.format(new Date(item.created_at))}`,
        action: item.node_id ? (
          <Link
            className="me-1.5 inline-flex min-w-0 items-center wrap-anywhere text-(length:--text-xs) font-medium text-(--accent-strong) hover:underline"
            to={`/nodes/${encodeURIComponent(item.node_id)}`}
            onClick={() => setOpen(false)}
          >
            查看节点{item.node_name ? ` ${item.node_name}` : ''}
          </Link>
        ) : undefined,
        time: notificationTimeFormat.format(new Date(item.created_at)),
        read: item.read,
        tone: item.event_kind === 'recovery' ? 'success' : 'warning',
      }))}
      onMarkAllRead={(unread) => markAllRead(unread.map((item) => item.id))}
      onReadChange={(item, read) => changeRead(item.id, read)}
      onRefresh={() => void refresh()}
      onOpenChange={(open) => {
        setOpen(open);
        if (open && !loading && !(realtime && synchronized.current)) void refresh();
      }}
    />
  );
}
