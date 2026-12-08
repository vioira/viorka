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
