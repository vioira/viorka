import { ApiError, type ApiTransport } from './client';
import type { TrafficRange } from './overview';

export type ChangeSubscription = {
  task_id?: string;
  kind: string;
  node_id?: string;
  through?: string;
  all?: boolean;
};

export type BrowserViewName = 'task_page' | 'task_summary' | 'minute_history' | 'metric_trends';
export type BrowserViewParams = {
  node?: string;
  range?: string;
  state?: string;
  pageIndex?: number;
  pageSize?: number;
  operation?: string;
  query?: string;
  since?: string;
  until?: string;
};

export type SocketEvent = { event: string; data?: unknown; generation?: number; status?: number };
type Pending = {
  resolve: (value: unknown) => void;
  reject: (error: unknown) => void;
  cleanup: () => void;
  message: string;
};

/** One authenticated transport per layout. Requests are never replayed after send. */
export class BrowserSocket {
  private socket?: WebSocket;
  private timer?: ReturnType<typeof setTimeout>;
  private stopped = false;
  private ready = false;
  private attempt = 0;
  private serial = 0;
  private generation = 0;
  private tcpHistory?: { node: string; range: string; generation: number };
  private tcpGeneration = 0;
  private overview?: {
    generation: number;
    traffic_generation: number;
    range: TrafficRange;
    timezone: string;
  };
  private overviewGeneration = 0;
  private views = new Map<BrowserViewName, BrowserViewParams & { generation: number }>();
  private viewGeneration = 0;
  private scope = '';
  private node = '';
  private engine = '';
  private enabled = true;
  private pending = new Map<string, Pending>();
  private changeSubscriptions = new Map<symbol, readonly ChangeSubscription[]>();
  private changes: ChangeSubscription[] = [];
  private subscriptionScheduled = false;
  private listeners = new Set<(event: SocketEvent) => void>();

  constructor(private csrf: string) {}

  subscribe(listener: (event: SocketEvent) => void) {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  }
  private emit(event: SocketEvent) {
    for (const listener of this.listeners) listener(event);
  }

  start() {
    this.stopped = false;
    this.connect();
  }
  private connect() {
    if (this.stopped) return;
    const url = new URL('/api/v1/ws', location.origin);
    url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:';
    const socket = new WebSocket(url, 'viorka.browser.v1');
    this.socket = socket;
    socket.onopen = () => {
      if (this.socket !== socket) return;
      socket.send(JSON.stringify({ type: 'hello', csrf: this.csrf, enabled: this.enabled }));
    };
    socket.onmessage = (message) => {
      if (this.socket !== socket) return;
      try {
        const frame = JSON.parse(message.data);
        if (!frame || typeof frame !== 'object') throw new Error();
        if (frame.type === 'response') {
          if (typeof frame.id !== 'string' || !Number.isInteger(frame.status)) throw new Error();
          const request = this.pending.get(frame.id);
          if (!request) return;
          this.pending.delete(frame.id);
          request.cleanup();
          if (frame.status >= 200 && frame.status < 300) request.resolve(frame.data);
          else
            request.reject(
              new ApiError(
                frame.data?.message || '操作失败，请重试。',
                'http',
                frame.status,
                frame.data?.code,
              ),
            );
          return;
        }
        if (frame.type !== 'event' || typeof frame.event !== 'string') throw new Error();
        if (frame.event === 'ready') {
          const first = !this.ready;
          this.ready = true;
          this.attempt = 0;
          if (first) {
            this.flushSubscription();
            for (const pending of this.pending.values()) {
              socket.send(pending.message);
            }
          }
        }
        if (
          (frame.event === 'metrics' || frame.event === 'metrics_error') &&
          frame.generation !== this.generation
        )
          return;
        if (
          (frame.event === 'tcp_history' || frame.event === 'tcp_history_error') &&
          (!this.tcpHistory || frame.generation !== this.tcpHistory.generation)
        )
          return;
        if (
          (frame.event === 'overview' || frame.event === 'overview_error') &&
          (!this.overview || frame.generation !== this.overview.generation)
        )
          return;
        if (
          (frame.event === 'overview_traffic' || frame.event === 'overview_traffic_error') &&
          (!this.overview || frame.generation !== this.overview.traffic_generation)
        )
          return;
        if (frame.event.startsWith('task_page') || frame.event.startsWith('task_summary')) {
          const name = frame.event.startsWith('task_page') ? 'task_page' : 'task_summary';
          if (!this.views.has(name) || this.views.get(name)?.generation !== frame.generation)
            return;
        }
        this.emit(frame);
      } catch {
        this.emit({ event: 'invalid' });
        socket.close(1002, 'invalid message');
      }
    };
    socket.onclose = (event) => {
      if (this.socket !== socket) return;
      this.socket = undefined;
      this.ready = false;
      for (const request of this.pending.values()) {
        request.cleanup();
        request.reject(new ApiError('连接中断，请重新读取操作结果。', 'network'));
      }
      this.pending.clear();
      // A policy close is terminal. Subscribers may synchronously issue a
      // request while handling "closed", so fence admission before emitting.
      if (event.code === 1008) this.stopped = true;
      this.emit({ event: event.code === 1008 ? 'closed' : 'disconnected' });
      if (!this.stopped && event.code !== 1008) {
        const delay = Math.min(1000 * 2 ** this.attempt++, 15000) * (0.8 + Math.random() * 0.4);
        this.timer = setTimeout(() => this.connect(), delay);
      }
    };
  }
  stop() {
    this.stopped = true;
    clearTimeout(this.timer);
    const socket = this.socket;
    this.socket = undefined;
    this.ready = false;
    socket?.close();
    for (const request of this.pending.values()) {
      request.cleanup();
      request.reject(new ApiError('连接已关闭。', 'network'));
    }
    this.pending.clear();
  }
  subscribeChanges(changes: readonly ChangeSubscription[]) {
    const key = Symbol();
    this.changeSubscriptions.set(key, changes);
    this.updateChanges();
    return () => {
      this.changeSubscriptions.delete(key);
      this.updateChanges();
    };
  }
  private updateChanges() {
    const unique = new Map<string, ChangeSubscription>();
    for (const items of this.changeSubscriptions.values()) {
      for (const item of items) unique.set(JSON.stringify(item), item);
    }
    const next = [...unique.entries()]
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([, item]) => item);
    if (JSON.stringify(next) === JSON.stringify(this.changes)) return;
    this.changes = next;
    this.sendSubscription();
  }
  setContext(node: string, enabled: boolean) {
    this.node = node;
    this.enabled = enabled;
    this.sendSubscription();
  }
  setEngine(engine: string) {
    this.engine = engine;
    this.sendSubscription();
  }
  setMetrics(scope: string) {
    this.scope = scope;
    this.generation++;
    this.sendSubscription();
    return this.generation;
  }
  setTCPHistory(node: string, range: string) {
    const generation = ++this.tcpGeneration;
    this.tcpHistory = node ? { node, range, generation } : undefined;
    this.sendSubscription();
    return generation;
  }
  clearTCPHistory(generation: number) {
    if (this.tcpHistory?.generation !== generation) return;
    this.tcpHistory = undefined;
    this.sendSubscription();
  }
  setOverview(range: TrafficRange, timezone: string, refresh = false) {
    const current = this.overview;
    if (!refresh && current?.range === range && current.timezone === timezone) return;
    const generation = ++this.overviewGeneration;
    this.overview = {
      generation: refresh || !current ? generation : current.generation,
      traffic_generation: generation,
      range,
      timezone,
    };
    this.sendSubscription();
  }
  clearOverview() {
    this.overview = undefined;
    this.sendSubscription();
  }
  subscribeView(
    name: BrowserViewName,
    params: BrowserViewParams,
    receive: (frame: SocketEvent) => void,
  ) {
    const generation = ++this.viewGeneration;
    const remove = this.subscribe((frame) => {
      if (
        frame.event === 'disconnected' ||
        frame.event === 'closed' ||
        frame.event === 'ready' ||
        (frame.generation === generation &&
          (frame.event === name || frame.event === `${name}_error`))
      )
        receive(frame);
    });
    this.views.set(name, { ...params, generation });
    this.sendSubscription();
    return () => {
      remove();
      if (this.views.get(name)?.generation === generation) {
        this.views.delete(name);
        this.sendSubscription();
      }
    };
  }
  private sendSubscription() {
    if (!this.ready || this.subscriptionScheduled) return;
    this.subscriptionScheduled = true;
    queueMicrotask(() => {
      this.subscriptionScheduled = false;
      this.flushSubscription();
    });
  }
  private flushSubscription() {
    this.subscriptionScheduled = false;
    if (this.ready)
      this.socket?.send(
        JSON.stringify({
          type: 'subscribe',
          changes: this.changes,
          tcp_history: this.tcpHistory,
          overview: this.overview,
          views: Object.fromEntries(this.views),
          node: this.node,
          engine: this.engine,
          enabled: this.enabled,
          scope: this.scope,
          generation: this.generation,
        }),
      );
  }
  request: ApiTransport = (method, params, { signal, timeoutMs }) =>
    new Promise((resolve, reject) => {
      if (signal?.aborted) {
        reject(signal.reason);
        return;
      }
      if (this.stopped || this.pending.size >= 64) {
        reject(new ApiError('连接不可用或操作过多，请稍后重试。', 'network'));
        return;
      }
      const id = `r${++this.serial}`;
      const finish = (error: unknown) => {
        this.pending.get(id)?.cleanup();
        this.pending.delete(id);
        reject(error);
      };
      const abort = () => finish(signal?.reason);
      const timer = setTimeout(
        () => finish(new ApiError('请求超时，请重新读取操作结果。', 'timeout')),
        timeoutMs,
      );
      const pending: Pending = {
        resolve,
        reject,
        cleanup: () => {
          clearTimeout(timer);
          signal?.removeEventListener('abort', abort);
        },
        message: JSON.stringify({ type: 'request', id, method, params }),
      };
      this.pending.set(id, pending);
      signal?.addEventListener('abort', abort, { once: true });
      if (!this.ready) return;
      const send = () => {
        if (this.ready && this.pending.has(id)) this.socket?.send(pending.message);
      };
      // A newly mounted view registers its changes in the same effect pass as
      // its first read. Let the coalesced subscription reach the wire first.
      if (this.subscriptionScheduled) queueMicrotask(send);
      else send();
    });
}
