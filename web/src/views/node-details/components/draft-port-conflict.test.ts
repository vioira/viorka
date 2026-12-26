import { expect, it } from 'vitest';
import type { EngineService } from '@/api/engines';
import { draftPortConflict } from './draft-port-conflict';

const saved: EngineService = {
  id: 'first',
  name: 'service',
  enabled: false,
  pending_delete: true,
  listen_host: '::',
  listen_port: 443,
  public_host: 'edge.example',
  public_port: 10443,
  target_host: 'target.example',
  target_port: 443,
  server_name: 'target.example',
};
it('reserves wildcard listeners until deletion is applied, separately for TCP and UDP', () => {
  expect(draftPortConflict({ ...saved, id: 'new', listen_host: '127.0.0.1' }, [saved])).toBe(saved);
  expect(draftPortConflict({ ...saved, id: 'other', protocol: 'udp' }, [saved])).toBeUndefined();
  expect(draftPortConflict(saved, [saved])).toBeUndefined();
});
it('rejects duplicate published UDP endpoints even at different listener ports', () => {
  const udp = { ...saved, protocol: 'hysteria2' as const };
  expect(
    draftPortConflict({ ...udp, id: 'tuic', protocol: 'tuic', listen_port: 8443 }, [udp]),
  ).toBe(udp);
  expect(draftPortConflict({ ...saved, id: 'other', listen_port: 8443 }, [saved])).toBeUndefined();
});

it('checks hopping ranges against disabled services, separate UDP listeners and NAT translations', () => {
  const hy = { ...saved, protocol: 'hysteria2' as const, hopping_ports: '20000-30000,443' };
  const other = {
    ...saved,
    id: 'other',
    protocol: 'tuic' as const,
    listen_port: 20000,
    public_port: 8443,
    public_host: 'elsewhere.example',
  };
  expect(draftPortConflict(other, [hy])).toBe(hy);
  expect(draftPortConflict(hy, [other])).toBe(other);
  expect(draftPortConflict(hy, [other], true)).toBeUndefined();
  const clash = { ...other, public_host: 'EDGE.example', public_port: 30000 };
  expect(draftPortConflict(hy, [clash], true)).toBe(clash);
  expect(
    draftPortConflict(
      { ...clash, protocol: 'hysteria2', public_port: 8443, hopping_ports: '29999-30001' },
      [hy],
      true,
    ),
  ).toBe(hy);
  expect(draftPortConflict({ ...clash, protocol: 'http' }, [hy])).toBeUndefined();
});
