import type { EngineService } from '@/api/engines';
import { isQuicProtocol } from '@/api/protocol-presets';
import { portSetsOverlap } from './hopping';

function canonicalHost(host: string) {
  if (host.includes(':')) {
    try {
      return new URL(`http://[${host}]/`).hostname.slice(1, -1);
    } catch {
      return host;
    }
  }
  return host.toLowerCase();
}
export function draftPortConflict(service: EngineService, items: EngineService[], nat = false) {
  const udp = (s: EngineService) => s.protocol === 'udp' || isQuicProtocol(s.protocol);
  const listener = canonicalHost(service.listen_host);
  return items.find((other) => {
    if (service.id === other.id || udp(service) !== udp(other)) return false;
    const prior = canonicalHost(other.listen_host);
    const conflict =
      listener === prior ||
      listener === '::' ||
      prior === '::' ||
      (!listener.includes(':') &&
        !prior.includes(':') &&
        (listener === '0.0.0.0' || prior === '0.0.0.0'));
    return (
      // Only the Panel can resolve translated ports from the NAT pool.
      (conflict &&
        portSetsOverlap(
          service.listen_port,
          nat ? undefined : service.hopping_ports,
          other.listen_port,
          nat ? undefined : other.hopping_ports,
        )) ||
      (udp(service) &&
        !!service.public_host &&
        service.public_port > 0 &&
        portSetsOverlap(
          service.public_port,
          service.hopping_ports,
          other.public_port,
          other.hopping_ports,
        ) &&
        canonicalHost(service.public_host) === canonicalHost(other.public_host))
    );
  });
}
