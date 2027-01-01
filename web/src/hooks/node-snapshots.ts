import {
  acceptsMetricSummary,
  clearsMetricSummary,
  type MetricSummary,
  recordMetricClear,
} from '@/api/metric-summary';
import type { NodeListItem, NodeRecord } from '@/api/nodes';
import { pick, SnapshotCache } from './snapshot-cache';

const detailTTL = 30_000;
const inventoryLimit = 2048;

// Project the read models explicitly. API decoders can accept extra fields.
// Neither monitoring history nor enrollment responses belong in a snapshot.
function basicNode(node: NodeRecord): NodeRecord {
  const { inventory, billing, categories, engines, location } = node;
  return {
    ...pick(
      node,
      'id',
      'name',
      'kind',
      'state',
      'last_seen_at',
      'os',
      'arch',
      'agent_version',
      'cpu_cores',
      'engine_capable',
      'engine_profile',
      'certificate_capable',
      'singbox_users_capable',
      'engine_recovery_state',
      'domain',
      'uptime_seconds',
      'uptime_sampled_at',
      'origin_migration',
    ),
    location: location && pick(location, 'country_code', 'subdivision', 'city'),
    billing:
      billing && pick(billing, 'revision', 'price', 'currency', 'period_months', 'expires_at'),
    inventory: inventory && {
      ...pick(
        inventory,
        'sampled_at',
        'os_id',
        'os_name',
        'os_version',
        'public_ipv4',
        'public_ipv6',
      ),
      errors: [...inventory.errors],
    },
    categories: categories?.map((c) => pick(c, 'id', 'kind', 'name', 'shared')),
    engines: engines?.map((e) => pick(e, 'name', 'version', 'verification_pending')),
  };
}

function summary(metrics: MetricSummary): MetricSummary {
  const { daily_traffic, tcp_probes } = metrics;
  return {
    ...pick(
      metrics,
      'ram_used',
      'ram_total',
      'load_1',
      'load_5',
      'load_15',
      'disk_used',
      'disk_available',
      'disk_total',
      'full_expires_at',
      'ipv4',
      'ipv6',
      'ip_expires_at',
      'quota_bytes',
      'period_rx_bytes',
      'period_tx_bytes',
      'traffic_billing_mode',
      'traffic_expires_at',
      'received_at',
      'expires_at',
      'cpu',
      'memory',
    ),
    daily_traffic:
      daily_traffic &&
      pick(
        daily_traffic,
        'day_start',
        'day_end',
        'rx_bytes',
        'tx_bytes',
        'sampled_at',
        'revision',
        'quality',
      ),
    tcp_probes: tcp_probes && {
      ...pick(tcp_probes, 'sampled_at', 'expires_at'),
      targets: tcp_probes.targets.map((t) => pick(t, 'name', 'target', 'ping', 'loss')),
    },
  };
}

export class NodeSnapshots {
  private readonly inventory = new SnapshotCache<{
    nodes: NodeListItem[];
    clearedThrough: Map<string, number>;
  }>(1, 60_000);
  private readonly details = new SnapshotCache<NodeRecord>(32, detailTTL);

  get version() {
    return this.inventory.version;
  }

  listState() {
    const inventory = this.inventory.read('all');
    return inventory && structuredClone(inventory);
  }

  list() {
    return this.listState()?.nodes;
  }

  detail(id: string) {
    const detail = this.details.read(id);
    if (detail) return structuredClone(detail);
    const item = this.inventory.read('all', detailTTL)?.nodes.find((node) => node.id === id);
    return item && basicNode(item);
  }

  // Display only. A list summary must never stand in for a monitoring snapshot
  // in the settings, health or metrics tabs.
  overviewMetrics(id: string) {
    const item = this.inventory.read('all', detailTTL)?.nodes.find((node) => node.id === id);
    return item?.metrics && structuredClone(item.metrics);
  }

  saveList(items: NodeListItem[], version: number, liveClears?: ReadonlyMap<string, number>) {
    if (version !== this.version) return;
    if (items.length > inventoryLimit) return this.clear();
    this.details.clear();
    // The node switcher also refreshes this cache, independently of useNodes.
    const previous = this.inventory.read('all');
    const oldClears = previous?.clearedThrough.size
      ? new Map(
          previous.nodes
            .filter((n) => previous.clearedThrough.has(n.id))
            .map((n) => [n.id, n.metrics]),
        )
      : undefined;
    const clearedThrough = new Map<string, number>();
    const nodes = items.map((item) => {
      const old = oldClears?.get(item.id);
      const through = liveClears?.get(item.id) ?? previous?.clearedThrough.get(item.id);
      let metrics = item.metrics;
      if (old && (!metrics || !acceptsMetricSummary(old, metrics, through))) metrics = old;
      if (through !== undefined && metrics && clearsMetricSummary(metrics))
        clearedThrough.set(item.id, through);
      return { ...basicNode(item), metrics: metrics && summary(metrics) };
    });
    this.inventory.write('all', { nodes, clearedThrough }, version);
  }

  saveDetail(node: NodeRecord, version: number) {
    if (version !== this.version) return;
    const basic = basicNode(node);
    this.details.write(node.id, basic, this.details.version);
    this.inventory.update('all', (inventory) => ({
      ...inventory,
      nodes: inventory.nodes.map((item) =>
        item.id === node.id ? { ...basic, metrics: item.metrics } : item,
      ),
    }));
  }

  applyMetrics(items: Record<string, MetricSummary>) {
    this.inventory.update('all', ({ nodes, clearedThrough }) => ({
      clearedThrough,
      nodes: nodes.map((node) => {
        const next = items[node.id];
        if (!next || !acceptsMetricSummary(node.metrics, next, clearedThrough.get(node.id)))
          return node;
        recordMetricClear(clearedThrough, node.id, node.metrics, next);
        return { ...node, metrics: summary(next) };
      }),
    }));
  }

  afterWrite = (path: string) => {
    if (/^\/(nodes|node-categories|engines|users|settings|auth|backups\/restore)(\/|$)/.test(path))
      this.clear();
  };

  clear() {
    this.inventory.clear();
    this.details.clear();
  }
}
