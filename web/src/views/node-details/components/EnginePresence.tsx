import { RefreshCw } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { ApiError } from '@/api/client';
import {
  type EnginePresenceSnapshot,
  type EngineRecord,
  getEnginePresence,
  type ServicePresence,
} from '@/api/engines';
import { nodeTime } from '@/api/nodes';
import { Button } from '@/components/arc/button/button';
import { Drawer, DrawerContent, DrawerTrigger } from '@/components/arc/drawer/drawer';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import DataTable, { type DataColumn } from '@/components/data-table';

const serviceColumns: DataColumn<ServicePresence>[] = [
  {
    key: 'service_name',
    label: '服务',
    render: (_, row) => <span className="wrap-anywhere">{row.service_name || row.service_id}</span>,
  },
  {
    key: 'assigned_user',
    label: '分配用户',
    sortable: false,
    render: (_, row) => (
      <span className="wrap-anywhere">{row.assigned_user?.username ?? '身份未知'}</span>
    ),
  },
];

const currentColumns: DataColumn<ServicePresence>[] = [
  ...serviceColumns,
  {
    key: 'peer_count',
    label: 'TCP 连接',
    numeric: true,
    render: (_, row) => <span className="tabular-nums">{row.peer_count ?? '未知'}</span>,
  },
  {
    key: 'peers',
    label: '来源 IP',
    sortable: false,
    mobileRole: 'wide',
    render: (_, row) =>
      row.peers.length ? (
        <ul className="space-y-1 font-mono text-(length:--text-xs) tabular-nums">
          {row.peers.map((ip) => (
            <li key={ip} className="wrap-anywhere">
              {ip}
            </li>
          ))}
        </ul>
      ) : row.peer_count === 0 ? (
        '无'
      ) : (
        '未采集'
      ),
  },
];

const historyColumns: DataColumn<ServicePresence>[] = [
  ...serviceColumns,
  {
    key: 'recent_peers',
    label: '来源 IP 与最后出现时间',
    sortable: false,
    mobileRole: 'wide',
    render: (_, row) => (
      <ul className="space-y-2 tabular-nums">
        {row.recent_peers.map((peer) => (
          <li key={peer.ip}>
            <div className="font-mono wrap-anywhere">{peer.ip}</div>
            <time className="text-text-secondary" dateTime={peer.last_seen_at}>
              {nodeTime(peer.last_seen_at)}
            </time>
          </li>
        ))}
      </ul>
    ),
  },
];

const views = [
  { value: 'current', label: '当前连接' },
  { value: 'history', label: '最近 IP' },
];

export default function EnginePresence({
  engine,
  online,
}: {
  engine: Pick<EngineRecord, 'id' | 'name'>;
  online: boolean;
}) {
  const [view, setView] = useState('current');
  const [open, setOpen] = useState(false);
  const [snapshot, setSnapshot] = useState<EnginePresenceSnapshot | null>(null);
  const [expired, setExpired] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const current = useRef<AbortController | null>(null);
  useEffect(() => () => current.current?.abort(), []);

  async function refresh() {
    current.current?.abort();
    const request = new AbortController();
    current.current = request;
    setLoading(true);
    setError('');
    try {
      const result = await getEnginePresence(engine.id, request.signal);
      if (request.signal.aborted) return;
      setSnapshot(result);
      setExpired(!(Date.parse(result.expires_at ?? '') > Date.now()));
    } catch (cause) {
      if (request.signal.aborted) return;
      if (cause instanceof ApiError && [401, 403, 404].includes(cause.status ?? 0))
        setSnapshot(null);
      setError(cause instanceof Error ? cause.message : '请重新读取在线情况。');
    } finally {
      if (!request.signal.aborted) setLoading(false);
    }
  }

  useEffect(() => {
    if (!open || snapshot?.state !== 'available' || !snapshot.expires_at) return;
    const timer = window.setTimeout(
      () => setExpired(true),
      Math.max(0, Date.parse(snapshot.expires_at) - Date.now()),
    );
    return () => window.clearTimeout(timer);
  }, [open, snapshot]);

  const fresh = online && snapshot?.state === 'available' && !expired;
  const stale = snapshot?.state === 'stale' || (snapshot?.state === 'available' && expired);
  const unknownMessage = !online
    ? '节点离线，当前在线情况未知'
    : stale
      ? '采样已过期，请刷新在线情况'
      : snapshot?.state === 'unavailable'
        ? '节点尚无可用采样'
        : '在线情况尚未读取';

  return (
    <Drawer
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (next) {
          setSnapshot(null);
          setView('current');
          void refresh();
        } else {
          current.current?.abort();
        }
      }}
    >
      <DrawerTrigger asChild>
        <Button size="sm" variant="secondary">
          查看在线用户
        </Button>
      </DrawerTrigger>
      <DrawerContent
        title={`${engine.name} 在线用户`}
        description={
          view === 'current'
            ? '统计已建立的 TCP 连接。用户按线路分配关系标注，共享连接无法识别具体账号。'
            : '每个服务最多保留近 24 小时出现的 16 个来源 IP，面板重启后重新记录。'
        }
        className="[--drawer-size:min(48rem,calc(100vw-var(--space-4)))]"
        footer={
          <Button variant="secondary" loading={loading} onClick={refresh}>
            <RefreshCw size={16} aria-hidden="true" />
            刷新在线情况
          </Button>
        }
      >
        <SegmentedControl
          className="mb-4"
          label="连接记录"
          options={views}
          value={view}
          onValueChange={setView}
        />
        {view === 'current' && snapshot?.observed_at && (
          <p className="mb-4 text-(length:--text-xs) text-text-secondary tabular-nums">
            采样时间 <time dateTime={snapshot.observed_at}>{nodeTime(snapshot.observed_at)}</time>
          </p>
        )}
        {view === 'current' ? (
          <DataTable
            caption="各服务在线情况"
            columns={currentColumns}
            rows={fresh ? snapshot.services : []}
            rowKey="service_id"
            loaded={fresh}
            loading={loading}
            error={error}
            emptyMessage="没有可观察的服务"
            unknownMessage={unknownMessage}
          />
        ) : (
          <DataTable
            caption="最近来源 IP"
            columns={historyColumns}
            rows={snapshot?.services.filter((service) => service.recent_peers.length > 0) ?? []}
            rowKey="service_id"
            loaded={snapshot !== null}
            loading={loading}
            error={error}
            emptyMessage="近 24 小时尚无来源 IP 记录"
          />
        )}
      </DrawerContent>
    </Drawer>
  );
}
