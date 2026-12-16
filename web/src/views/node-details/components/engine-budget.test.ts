import { expect, it } from 'vitest';
import type { EngineDraft, EngineService } from '@/api/engines';
import { engineBudget } from './engine-budget';

it('counts enabled services, pending authorizations and both sing-box multipliers', () => {
  const service = { id: 's', enabled: true, shared_users: true } as EngineService;
  const services = [service, { ...service, enabled: false }, { ...service, pending_delete: true }];
  const draft = { services, routing: { outbound_ids: Array(4), rules: Array(16) } } as EngineDraft;
  const estimate = { draft, shared_grants: { s: { confirmed: 28, pending: 2, meter_pending: 1 } } };
  expect(
    engineBudget({ ...estimate, name: 'sing-box' }, services).map(([, n, max]) => [n, max]),
  ).toEqual([
    [1, 8],
    [4, 4],
    [16, 16],
    [31, 128],
    [527, 512],
    [155, 256],
  ]);
  expect(engineBudget({ ...estimate, name: 'xray' }, services)).toHaveLength(4);
  const uncertain = engineBudget({ draft, name: 'sing-box' }, services);
  expect(uncertain.slice(3).map(([, count]) => count)).toEqual([undefined, undefined, undefined]);
  expect(
    engineBudget({ draft, name: 'realm' }, Array(9).fill({ ...service, shared_users: false })),
  ).toEqual([['启用服务', 9, 8]]);
});
