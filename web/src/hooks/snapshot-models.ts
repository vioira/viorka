import type { AuditRecord } from '@/api/audit';
import type { MemberList, UserQuota } from '@/api/members';
import type { Outbound } from '@/api/outbounds';
import type { Overview, OverviewTraffic } from '@/api/overview';
import type { Page } from '@/api/pagination';
import type { ProtocolPreset } from '@/api/protocol-presets';
import type { listProxyServices } from '@/api/proxy-services';
import type { RelayList, RelayPathSummary } from '@/api/relays';
import type { TaskPage, TaskSummary } from '@/api/tasks';
import { isTrafficQualityFlag } from '@/utils/traffic-quality';
import { pick } from './snapshot-cache';

export function taskStats(stats: TaskSummary) {
  return pick(stats, 'since', 'until', 'total', 'succeeded', 'failed', 'active', 'success_rate');
}

export function taskRows(page: TaskPage) {
  return {
    total: page.total,
    items: page.items.map((t) => ({
      ...pick(
        t,
        'id',
        'node_id',
        'node_name',
        'operation_name',
        'state',
        'attempt',
        'max_attempts',
        'created_at',
        'updated_at',
        'error_code',
        'blocked_reason',
      ),
      relay_probe: t.relay_probe && pick(t.relay_probe, 'source', 'listen', 'dial'),
    })),
  };
}

export function overviewStats(stats: Overview): Overview {
  const { throughput, relays, certificates, agents, billing, members } = stats;
  return {
    ...pick(
      stats,
      'nodes',
      'online',
      'offline',
      'pending',
      'disabled',
      'services',
      'synced',
      'pending_services',
      'failed_services',
    ),
    tasks: taskStats(stats.tasks),
    // No action URLs, navigation state or diagnostic payloads.
    attention: stats.attention.map((a) =>
      pick(a, 'node_id', 'title', 'detail', 'tone', 'category', 'occurred_at'),
    ),
    throughput:
      throughput &&
      pick(
        throughput,
        'rx_bytes_per_second',
        'tx_bytes_per_second',
        'reporting_nodes',
        'online_nodes',
      ),
    protocols: stats.protocols?.map((p) => pick(p, 'protocol', 'count')),
    relays: relays && pick(relays, 'total', 'passed', 'failed', 'pending', 'stopped', 'note'),
    certificates:
      certificates &&
      pick(
        certificates,
        'total',
        'expiring_soon',
        'expired',
        'nearest_name',
        'nearest_days',
        'scan_error_count',
      ),
    agents: agents && pick(agents, 'total', 'up_to_date', 'updatable', 'latest_version'),
    billing: billing && pick(billing, 'tracked_nodes', 'expiring_7d', 'expired'),
    members: members && {
      ...pick(
        members,
        'total',
        'healthy',
        'quota',
        'attention',
        'inactive',
        'total_used_bytes',
        'fetches_24h',
        'fetches_24h_partial',
      ),
      clients: members.clients.map((c) => pick(c, 'format', 'count')),
      top_members: members.top_members.map((m) =>
        pick(m, 'id', 'username', 'used_bytes', 'limit_bytes', 'status', 'kind'),
      ),
    },
    recent_tasks: stats.recent_tasks?.map((t) => ({
      ...pick(
        t,
        'id',
        'node_id',
        'node_name',
        'operation',
        'operation_name',
        'state',
        'updated_at',
      ),
      relay_probe: t.relay_probe && pick(t.relay_probe, 'source', 'listen', 'dial'),
    })),
    recent_audit: stats.recent_audit?.map((a) =>
      pick(
        a,
        'id',
        'actor',
        'action',
        'action_label',
        'resource_type',
        'resource_id',
        'created_at',
      ),
    ),
  };
}

export function trafficStats(data: OverviewTraffic): OverviewTraffic {
  return {
    ...pick(data, 'start', 'end', 'timezone', 'expected_nodes', 'rx_bytes', 'tx_bytes', 'partial'),
    points: data.points.map((p) =>
      pick(p, 'date', 'rx_bytes', 'tx_bytes', 'reporting_nodes', 'partial', 'sampled_at'),
    ),
    top_nodes: data.top_nodes?.map((n) => ({
      ...pick(
        n,
        'node_id',
        'name',
        'country_code',
        'state',
        'rx_bytes',
        'tx_bytes',
        'quota_used_bytes',
        'quota_limit_bytes',
        'quota_estimated',
      ),
      quota_quality: Array.isArray(n.quota_quality)
        ? n.quota_quality.filter(isTrafficQualityFlag)
        : undefined,
    })),
  };
}

export function presetCards(page: Page<ProtocolPreset>) {
  return {
    total: page.total,
    items: page.items.map(({ id, config, reference_issues, referenceable }) => ({
      id,
      referenceable,
      config: pick(
        config,
        'name',
        'protocol',
        'port',
        'method',
        'transport',
        'security',
        'site',
        'target',
        'cdn_host',
        'server_name',
        'fingerprint',
        'certificate',
        'certificate_id',
        'certificate_domains',
      ),
      shortIdCount: config.short_ids?.length,
      supportedEngines: ['sing-box', 'xray'].filter((engine) => reference_issues?.[engine] === ''),
    })),
  };
}

export function outboundCards(page: Page<Outbound>) {
  return {
    total: page.total,
    items: page.items.map((o) => ({
      ...pick(o, 'id', 'references', 'has_uuid', 'has_password'),
      config: pick(o.config, 'name', 'type', 'server', 'server_port', 'tls'),
      hasUsername: Boolean(o.config.username),
    })),
  };
}

const quota = (q: UserQuota) =>
  pick(q, 'limit_bytes', 'used_bytes', 'expires_at', 'reset_day', 'status');
export function memberCards(page: MemberList) {
  return {
    total: page.total,
    counts: pick(page.counts, 'all', 'healthy', 'attention', 'quota', 'inactive'),
    items: page.items.map((m) => ({
      ...pick(
        m,
        'id',
        'username',
        'disabled',
        'relay_count',
        'has_subscription',
        'subscription_revoked',
        'service_total',
        'service_available',
        'service_pending',
        'service_attention',
      ),
      subscription_quota: quota(m.subscription_quota),
      relay_quota: quota(m.relay_quota),
      tags: m.tags?.map((tag) => pick(tag, 'id', 'name', 'tone')),
      last_access: m.last_access && pick(m.last_access, 'at'),
    })),
  };
}

export function serviceCards(page: Awaited<ReturnType<typeof listProxyServices>>) {
  return {
    ...pick(page, 'total', 'restricted', 'managed_relay_count'),
    counts: pick(page.counts, 'all', 'running', 'pending', 'attention'),
    nodes: page.nodes.map((n) => pick(n, 'id', 'name', 'state')),
    items: page.items.map((s) => ({
      ...pick(
        s,
        'id',
        'protocol',
        'preset_name',
        'runtime',
        'configuration',
        'shared_users_capable',
        'authorized_user_count',
        'confirmed_user_count',
        'pending_user_count',
      ),
      node: pick(s.node, 'id', 'name', 'state', 'last_seen_at'),
      engine: pick(
        s.engine,
        'name',
        'version',
        'status',
        'sync_state',
        'sync_error',
        'desired_revision',
        'observed_revision',
      ),
      service: pick(
        s.service,
        'name',
        'protocol',
        'public_host',
        'public_port',
        'listen_host',
        'listen_port',
        'preset_id',
        'port_override',
        'shared_users',
        'pending_delete',
      ),
      hasSniOverride: Boolean(s.service.sni_override),
      published_endpoint: s.published_endpoint && pick(s.published_endpoint, 'host', 'port'),
      relay_summary: pick(s.relay_summary, 'total', 'available', 'attention', 'pending', 'role'),
    })),
  };
}

function pathCard(path: RelayPathSummary) {
  return {
    ...pick(
      path,
      'name',
      'engine_id',
      'landing_engine_id',
      'landing_service_id',
      'version',
      'landing_name',
      'landing_protocol',
    ),
    public: pick(path.public, 'host', 'port'),
    listen: pick(path.listen, 'host', 'port'),
    dial: pick(path.dial, 'host', 'port'),
  };
}

export function relayCards(page: RelayList): RelayList {
  return {
    total: page.total,
    counts: pick(page.counts, 'all', 'available', 'pending', 'attention'),
    entries: page.entries.map((e) => pick(e, 'label', 'value')),
    landings: page.landings.map((e) => pick(e, 'label', 'value')),
    items: page.items.map((r) => ({
      ...pick(
        r,
        'id',
        'entry_node',
        'entry_name',
        'serving_revision',
        'target_revision',
        'observed_revision',
        'online',
        'public_stale',
        'applied_running',
        'task_state',
        'stopped_at',
        'removed_at',
        'reason',
        'cleanup_only',
        'credential_pending',
        'listen_state',
        'dial_state',
        'public_state',
      ),
      can_manage: false,
      draft: pathCard(r.draft),
      serving_path: r.serving_path && pathCard(r.serving_path),
      published: r.published && pathCard(r.published),
    })),
  };
}

export function auditRows(page: Page<AuditRecord>) {
  return {
    total: page.total,
    items: page.items.map((a) =>
      pick(a, 'id', 'kind', 'actor', 'action', 'target', 'ip', 'countryCode', 'region', 'time'),
    ),
  };
}
