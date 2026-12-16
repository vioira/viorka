import type { EngineRecord, EngineService } from '@/api/engines';

// Advisory estimate. The Agent checks its own version, rendered command and
// local grants, which can differ from the latest Panel observation.
export function engineBudget(
  engine: Pick<EngineRecord, 'name' | 'draft' | 'shared_grants'>,
  services: EngineService[],
) {
  const active = services.filter((s) => s.enabled && !s.pending_delete);
  const routing = engine.draft.routing;
  const outbound = routing?.outbound_ids.length ?? 0;
  const rules = routing?.rules.length ?? 0;
  const counts: [string, number | undefined, number][] = [['启用服务', active.length, 8]];
  if (engine.name !== 'realm') counts.push(['出站', outbound, 4], ['路由规则', rules, 16]);
  const shared = active.filter((s) => s.shared_users);
  if (shared.length) {
    const grants = shared.map((service) => engine.shared_grants?.[service.id]);
    const users = grants.every((entry) => entry !== undefined)
      ? grants.reduce(
          (sum, entry) => sum + entry.confirmed + entry.pending + (entry.meter_pending ?? 0),
          0,
        )
      : undefined;
    counts.push(['预计共享授权', users, 128]);
    if (engine.name === 'sing-box') {
      counts.push(
        ['授权 ×（规则 + 1）', users === undefined ? undefined : users * (rules + 1), 512],
        ['授权 ×（出站 + 1）', users === undefined ? undefined : users * (outbound + 1), 256],
      );
    }
  }
  return counts;
}
