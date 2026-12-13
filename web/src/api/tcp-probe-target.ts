// Match protocol/v1.ProbeTargetKey. Keep the original spelling in settings,
// samples and labels. Only the comparison key is normalized.
function probeHost(host: string): string | undefined {
  let name: string;
  if (host.includes(':')) {
    if (!/^[\da-f:.]+$/i.test(host)) return;
    try {
      name = new URL(`http://[${host}]/`).hostname.slice(1, -1);
    } catch {
      return;
    }
    if (name === '::' || /^ff[\da-f]{2}:/.test(name)) return;
    const mapped = /^::ffff:([\da-f]+):([\da-f]+)$/.exec(name);
    if (!mapped) return name;
    const high = Number.parseInt(mapped[1], 16);
    const low = Number.parseInt(mapped[2], 16);
    name = [high >> 8, high & 255, low >> 8, low & 255].join('.');
  } else {
    if (host.length > 253) return;
    name = host.replace(/\.$/, '');
    if (!name.split('.').every((label) => /^[a-z\d](?:[a-z\d-]{0,61}[a-z\d])?$/i.test(label)))
      return;
    name = name.toLowerCase();
    if (host.endsWith('.')) return name;
  }
  // Single labels and numeric DNS names are valid probe hosts. Only apply
  // the IPv4 check to strict dotted-decimal literals, as netip.ParseAddr does.
  const parts = name.split('.');
  if (
    parts.length === 4 &&
    parts.every((s) => /^(?:0|[1-9]\d{0,2})$/.test(s) && Number(s) <= 255)
  ) {
    const first = Number(parts[0]);
    if (name === '0.0.0.0' || (first >= 224 && first <= 239)) return;
  }
  return name;
}

type ProbeTarget = { key: string; port?: number } | { error: 'host' | 'port' };

export function parseProbeTarget(target: string): ProbeTarget {
  if (target.length > 259) return { error: 'host' };
  if (target.startsWith('icmp:')) {
    const host = probeHost(target.slice(5));
    return host ? { key: `icmp:${host}` } : { error: 'host' };
  }
  const match = /^(?:\[([^\]]+)\]|([^:]+)):([^:]*)$/.exec(target);
  if (!match) return { error: 'host' };
  const port = Number(match[3]);
  if (!/^\+?\d+$/.test(match[3]) || port < 1 || port > 65535) return { error: 'port' };
  const host = probeHost(match[1] ?? match[2]);
  if (!host) return { error: 'host' };
  return { key: `tcp:${host.includes(':') ? `[${host}]` : host}:${port}`, port };
}

export function probeTargetKey(target: unknown) {
  if (typeof target !== 'string') return;
  const parsed = parseProbeTarget(target);
  if ('key' in parsed) return parsed.key;
}

export function uniqueProbeKeys(targets: unknown, max: number) {
  if (!Array.isArray(targets) || targets.length > max) return;
  const keys = new Set<string>();
  for (const target of targets) {
    const key = probeTargetKey(target);
    if (!key || keys.has(key)) return;
    keys.add(key);
  }
  return keys;
}
