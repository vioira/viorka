import type { BadgeTone } from '@/components/arc/badge/badge';

export function formatDecimalBytes(bytes: number | bigint | string | null | undefined): string {
  if (bytes == null) return '—';
  const value = typeof bytes === 'bigint' ? Number(bytes) : Number(bytes);
  if (!Number.isFinite(value) || value < 0) return '—';
  if (value >= 1e12) return `${(value / 1e12).toFixed(2)} TB`;
  if (value >= 1e9) return `${(value / 1e9).toFixed(2)} GB`;
  if (value >= 1e6) return `${(value / 1e6).toFixed(1)} MB`;
  if (value >= 1e3) return `${(value / 1e3).toFixed(1)} KB`;
  return `${Math.round(value)} B`;
}

export function formatBitRate(bytesPerSecond: number | undefined): string {
  if (bytesPerSecond == null || !Number.isFinite(bytesPerSecond) || bytesPerSecond < 0) {
    return '无采样';
  }
  const bits = bytesPerSecond * 8;
  if (bits >= 1e9) return `${(bits / 1e9).toFixed(2)} Gbps`;
  if (bits >= 1e6) return `${(bits / 1e6).toFixed(1)} Mbps`;
  if (bits >= 1e3) return `${(bits / 1e3).toFixed(1)} Kbps`;
  return `${Math.round(bits)} bps`;
}

export function protocolMeta(protocol: string): { label: string; color: string } {
  switch (protocol) {
    case 'vless':
      return { label: 'VLESS REALITY', color: 'var(--accent)' };
    case 'hysteria2':
      return { label: 'Hysteria2', color: 'var(--traffic-upload)' };
    case 'tuic':
      return { label: 'TUIC v5', color: 'var(--metric-swap)' };
    case 'shadowsocks':
      return { label: 'Shadowsocks', color: 'var(--metric-memory)' };
    case 'socks5':
      return { label: 'SOCKS5', color: 'var(--metric-load_one)' };
    case 'http':
      return { label: 'HTTP', color: 'var(--metric-disk)' };
    case 'realm':
      return { label: 'Realm 转发', color: 'var(--info)' };
    default:
      return { label: '其他协议', color: 'var(--text-muted)' };
  }
}

export function clientFormatLabel(format: string): string {
  switch (format) {
    case 'mihomo':
      return 'Mihomo';
    case 'sing-box':
      return 'sing-box';
    case 'loon':
      return 'Loon';
    case 'shadowrocket':
      return 'Shadowrocket';
    case 'quantumult-x':
      return 'Quantumult X';
    case 'surge':
      return 'Surge';
    case 'stash':
      return 'Stash';
    case 'generic':
      return '通用 Base64';
    default:
      return format;
  }
}

export function taskStateMeta(state: string): { label: string; tone: BadgeTone } {
  switch (state) {
    case 'succeeded':
      return { label: '成功', tone: 'success' };
    case 'failed':
    case 'rolled_back':
      return { label: '失败', tone: 'danger' };
    case 'running':
    case 'dispatched':
    case 'accepted':
    case 'queued':
      return { label: '执行中', tone: 'info' };
    case 'cancelled':
      return { label: '已取消', tone: 'neutral' };
    default:
      return { label: state, tone: 'neutral' };
  }
}

export function formatCompactTime(iso?: string): string {
  if (!iso) return '';
  const ts = Date.parse(iso);
  if (!Number.isFinite(ts)) return '';
  const date = new Date(ts);
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

export function attentionCategoryLabel(category?: string): string {
  switch (category) {
    case 'node':
      return '节点';
    case 'service':
      return '服务与中转';
    case 'lifecycle':
      return '证书与续费';
    case 'member':
      return '成员';
    default:
      return '运行异常';
  }
}
