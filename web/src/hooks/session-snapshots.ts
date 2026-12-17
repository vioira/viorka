import type { BrowserSocket } from '@/api/browser-socket';
import { onApiDenied, onApiWrite } from '@/api/client';
import { NodeSnapshots } from './node-snapshots';
import { SnapshotCache } from './snapshot-cache';
import {
  auditRows,
  memberCards,
  outboundCards,
  overviewStats,
  presetCards,
  relayCards,
  serviceCards,
  taskRows,
  taskStats,
  trafficStats,
} from './snapshot-models';

type Invalidation = 'write' | 'reset' | 'denied';

// Only projected display data crosses a page lifetime. A write invalidates
// in-flight reads. Losing the access boundary also revokes the active display.
export class DisplayCache<T, S> {
  private readonly entries: SnapshotCache<S>;
  private readonly listeners = new Set<() => void>();
  access = 0;
  denied = false;

  constructor(
    capacity: number,
    ttl: number,
    private readonly project: (data: T) => S,
  ) {
    this.entries = new SnapshotCache(capacity, ttl);
  }

  version = () => this.entries.version;
  subscribe = (notify: () => void) => {
    this.listeners.add(notify);
    return () => {
      this.listeners.delete(notify);
    };
  };

  read(key: string) {
    return structuredClone(this.entries.read(key));
  }

  save(key: string, data: T, version: number) {
    if (version !== this.version()) return;
    const summary = this.project(data);
    // Do not retain oversized filter keys or unbounded option lists.
    if (key.length <= 2048 && JSON.stringify(summary).length <= 262144)
      this.entries.write(key, structuredClone(summary), version);
    else this.entries.remove(key);
    return summary;
  }

  clear(reason: Invalidation) {
    this.entries.clear();
    if (reason !== 'write') this.access++;
    this.denied = reason === 'denied';
    for (const notify of this.listeners) notify();
  }
}

export class SessionSnapshots {
  readonly nodes = new NodeSnapshots();
  readonly overview = new DisplayCache(3, 30_000, overviewStats);
  readonly traffic = new DisplayCache(6, 30_000, trafficStats);
  readonly services = new DisplayCache(8, 30_000, serviceCards);
  readonly relays = new DisplayCache(8, 30_000, relayCards);
  readonly presets = new DisplayCache(6, 300_000, presetCards);
  readonly outbounds = new DisplayCache(6, 300_000, outboundCards);
  readonly members = new DisplayCache(8, 30_000, memberCards);
  readonly tasks = new DisplayCache(8, 15_000, taskRows);
  readonly summary = new DisplayCache(1, 15_000, taskStats);
  readonly audit = new DisplayCache(8, 60_000, auditRows);

  private clear(reason: Invalidation) {
    this.nodes.clear();
    for (const cache of [
      this.overview,
      this.traffic,
      this.services,
      this.relays,
      this.presets,
      this.outbounds,
      this.members,
      this.tasks,
      this.summary,
      this.audit,
    ])
      cache.clear(reason);
  }

  afterWrite = (path: string) => {
    if (path === '/settings/notifications/sampling') return;
    if (/^\/auth\/logout/.test(path)) return this.clear('denied');
    if (/^\/(users|auth|backups\/restore)(\/|$)|\/engine-access(\/|$)/.test(path))
      return this.clear('reset');

    this.nodes.afterWrite(path);
    this.audit.clear('write');
    // Read-like POSTs may be audited but don't change the returned configuration.
    if (path.startsWith('/members/')) {
      // A grant deletion ends with a service ID, which can itself be "connections".
      if (/^\/members\/[^/]+\/grants\/[^/]+\/[^/]+\/connection$/.test(path)) return;
    } else if (/\/(preview|parse|connections)$/.test(path) || path.startsWith('/notifications/')) {
      return;
    }
    this.overview.clear('write');
    this.traffic.clear('write');
    this.tasks.clear('write');
    this.summary.clear('write');
    this.services.clear('write');
    this.relays.clear('write');
    this.members.clear('write');
    if (/^\/(protocol-presets|nodes|engines|settings)(\/|$)/.test(path))
      this.presets.clear('write');
    if (/^\/(outbounds|nodes|engines|settings)(\/|$)/.test(path)) this.outbounds.clear('write');
  };

  listen(socket: BrowserSocket) {
    const stopWrites = onApiWrite(this.afterWrite);
    const stopDenials = onApiDenied(() => this.clear('denied'));
    let ready = false;
    const disconnect = socket.subscribe((frame) => {
      if (frame.event === 'closed' || frame.status === 401 || frame.status === 403)
        this.clear('denied');
      if (frame.event === 'ready') {
        // Reconnect, a changed grant or a server-side queue reset.
        if (ready) this.clear('reset');
        ready = true;
      }
    });
    return () => {
      stopWrites();
      stopDenials();
      disconnect();
      this.clear('reset');
    };
  }
}
