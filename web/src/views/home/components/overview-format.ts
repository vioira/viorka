import { relayProbeIssue, type TaskRelayProbe } from '@/api/task-diagnostics';
import type { BadgeTone } from '@/components/arc/badge/badge';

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

export function taskStateMeta(
  state: string,
  probe?: TaskRelayProbe,
): { label: string; tone: BadgeTone } {
  const issue = relayProbeIssue(state, probe);
  if (issue) return { label: issue, tone: 'danger' };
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
