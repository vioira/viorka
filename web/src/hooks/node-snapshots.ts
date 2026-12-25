import type { MetricSummary } from '@/api/metric-summary';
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
  private readonly inventory = new SnapshotCache<NodeListItem[]>(1, 60_000);
  private readonly details = new SnapshotCache<NodeRecord>(32, detailTTL);

  get version() {
    return this.inventory.version;
  }

  list() {
    const items = this.inventory.read('all');
    return items && structuredClone(items);
  }

  detail(id: string) {
    const detail = this.details.read(id);
    if (detail) return structuredClone(detail);
    const item = this.inventory.read('all', detailTTL)?.find((node) => node.id === id);
    return item && basicNode(item);
  }

  // Display only. A list summary must never stand in for a monitoring snapshot
  // in the settings, health or metrics tabs.
  overviewMetrics(id: string) {
    const item = this.inventory.read('all', detailTTL)?.find((node) => node.id === id);
    return item?.metrics && structuredClone(item.metrics);
  }

  saveList(items: NodeListItem[], version: number) {
    if (version !== this.version) return;
    if (items.length > inventoryLimit) return this.clear();
    this.details.clear();
    this.inventory.write(
      'all',
      items.map((item) => ({
        ...basicNode(item),
        metrics: item.metrics && summary(item.metrics),
      })),
      version,
    );
  }

  saveDetail(node: NodeRecord, version: number) {
    if (version !== this.version) return;
    const basic = basicNode(node);
    this.details.write(node.id, basic, this.details.version);
    this.inventory.update('all', (items) =>
      items.map((item) => (item.id === node.id ? { ...basic, metrics: item.metrics } : item)),
    );
  }

  applyMetrics(items: Record<string, MetricSummary>) {
    this.inventory.update('all', (nodes) =>
      nodes.map((node) => {
        const next = items[node.id];
        if (
          !next ||
          (node.metrics && Date.parse(next.received_at) < Date.parse(node.metrics.received_at))
        )
          return node;
        return { ...node, metrics: summary(next) };
      }),
    );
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
