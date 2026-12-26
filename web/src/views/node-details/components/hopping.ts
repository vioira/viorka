import type { EngineService } from '@/api/engines';

type PortRange = { start: number; end: number };

function overlap(a: PortRange, b: PortRange) {
  return a.start <= b.end && b.start <= a.end;
}

// Mirror protocol/v1.ParseHoppingPorts without expanding large ranges.
export function parseHoppingPorts(raw?: string) {
  if (!raw || raw.length > 191) return;
  const parts = raw.split(',');
  if (parts.length > 16) return;
  const ranges: PortRange[] = [];
  let count = 0;
  for (const part of parts) {
    const match = /^([1-9]\d{0,4})(?:-([1-9]\d{0,4}))?$/.exec(part);
    if (!match) return;
    const start = Number(match[1]);
    const end = Number(match[2] ?? match[1]);
    const range = { start, end };
    if (end < start || end > 65535 || ranges.some((r) => overlap(r, range))) return;
    ranges.push(range);
    count += end - start + 1;
  }
  return count >= 2 ? { ranges, count } : undefined;
}

export function portSetsOverlap(
  a: number,
  portsA: string | undefined,
  b: number,
  portsB: string | undefined,
) {
  if (a === b) return true;
  if (!portsA && !portsB) return false;
  const left = parseHoppingPorts(portsA)?.ranges ?? [];
  const right = parseHoppingPorts(portsB)?.ranges ?? [];
  return (
    left.some((r) => (r.start <= b && b <= r.end) || right.some((s) => overlap(r, s))) ||
    right.some((r) => r.start <= a && a <= r.end)
  );
}

export const hoppingUnavailable =
  '请升级 Linux Agent，并确认节点支持 nftables 且具有网络管理权限。';

export function hoppingIssue(value: EngineService, capable?: boolean) {
  if (value.hopping_ports === undefined) return;
  if (!capable) return hoppingUnavailable;
  if (!value.public_host.trim()) return '请填写公网地址和主端口。';
  if (!parseHoppingPorts(value.hopping_ports)) {
    return '请填写至少 2 个不同的端口，端口号为 1 至 65535。最多 16 段，逗号分隔，范围不能重叠。';
  }
  const seconds = value.hop_interval ?? 0;
  if (!Number.isInteger(seconds) || seconds < 5 || seconds > 86400)
    return '跳跃间隔须为 5 至 86400 秒的整数。';
}
