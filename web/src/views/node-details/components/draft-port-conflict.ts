import type { EngineService } from '@/api/engines';
import { isQuicProtocol } from '@/api/protocol-presets';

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
export function draftPortConflict(service: EngineService, items: EngineService[]) {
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
      (service.listen_port === other.listen_port && conflict) ||
      (udp(service) &&
        !!service.public_host &&
        service.public_port > 0 &&
        service.public_port === other.public_port &&
        canonicalHost(service.public_host) === canonicalHost(other.public_host))
    );
  });
}
