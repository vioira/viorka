import {
  ArrowRightLeft,
  BellRing,
  ExternalLink,
  FileCode2,
  GitBranch,
  Globe,
  History,
  KeyRound,
  LayoutGrid,
  ListTodo,
  LockKeyhole,
  Network,
  Palette,
  Plus,
  RotateCcw,
  Rss,
  ScrollText,
  Search,
  SearchX,
  Server,
  Settings,
  ShieldCheck,
  SlidersHorizontal,
  SunMoon,
  Upload,
  User,
  Users,
  Waypoints,
} from 'lucide-react';
import {
  type KeyboardEvent as ReactKeyboardEvent,
  type ReactNode,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { useLocation, useNavigate } from 'react-router';
import type { Session } from '@/api/auth';
import { type SearchItem, searchEntities } from '@/api/entity-search';
import { Button } from '@/components/arc/button/button';
import {
  CommandPalette as ArcCommandPalette,
  type CommandItem,
  matchesCommandQuery,
} from '@/components/arc/command-palette/command-palette';
import { Dialog, DialogContent, DialogTrigger } from '@/components/arc/dialog/dialog';
import { PALETTES, usePalette } from '@/hooks/use-palette';
import { useTheme } from '@/hooks/use-theme';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import { getRecentVisits, type RecentVisit } from './recent-visits';

export type ConsoleRole = Session['user']['role'];
export type SearchScope =
  | 'all'
  | 'page'
  | 'node'
  | 'service'
  | 'relay'
  | 'preset'
  | 'outbound'
  | 'certificate'
  | 'template'
  | 'rule'
  | 'member';

export interface ConsoleCommand extends CommandItem {
  path: string;
  scope: Exclude<SearchScope, 'all'>;
  adminOnly?: boolean;
  manageOnly?: boolean;
  actionKind?: 'toggle-theme' | 'cycle-palette' | 'change-password';
}

interface ScopeOption {
  id: SearchScope;
  label: string;
  adminOnly?: boolean;
}

const SCOPE_OPTIONS: ScopeOption[] = [
  { id: 'all', label: '全部' },
  { id: 'page', label: '页面与操作' },
  { id: 'node', label: '节点' },
  { id: 'service', label: '服务' },
  { id: 'relay', label: '中转' },
  { id: 'preset', label: '协议' },
  { id: 'outbound', label: '出口' },
  { id: 'certificate', label: '证书' },
  { id: 'template', label: '模板' },
  { id: 'rule', label: '规则' },
  { id: 'member', label: '成员', adminOnly: true },
];

const iconProps = { size: 16, strokeWidth: 1.75, 'aria-hidden': true as const };

const STATIC_COMMANDS: ConsoleCommand[] = [
  // Quick Actions
  {
    id: 'action-add-node',
    label: '添加节点',
    description: '生成节点安装令牌',
    group: '快捷操作',
    scope: 'page',
    path: '/nodes?create=1',
    icon: <Plus {...iconProps} />,
    keywords: ['node', 'add', 'create', 'enroll', 'token', '节点', '添加', '新建'],
    adminOnly: true,
  },
  {
    id: 'action-create-relay',
    label: '创建中转线路',
    description: 'Realm 单跳中转',
    group: '快捷操作',
    scope: 'page',
    path: '/proxy/relays?create=1',
    icon: <Plus {...iconProps} />,
    keywords: ['relay', 'realm', 'create', 'new', 'forward', '中转', '新建'],
    manageOnly: true,
  },
  {
    id: 'action-create-preset',
    label: '新建协议配置',
    description: '实例共享入站预设',
    group: '快捷操作',
    scope: 'page',
    path: '/proxy/protocol-presets/new',
    icon: <Plus {...iconProps} />,
    keywords: ['preset', 'protocol', 'vless', 'hysteria2', 'tuic', 'shadowsocks', '协议', '新建'],
    manageOnly: true,
  },
  {
    id: 'action-create-outbound',
    label: '新建出口配置',
    description: 'sing-box 分流出口',
    group: '快捷操作',
    scope: 'page',
    path: '/proxy/outbounds/new',
    icon: <Plus {...iconProps} />,
    keywords: ['outbound', 'socks5', 'http', 'vless', 'shadowsocks', '出口', '新建'],
    manageOnly: true,
  },
  {
    id: 'action-upload-certificate',
    label: '上传集中证书',
    description: '代理 / 证书管理',
    group: '快捷操作',
    scope: 'page',
    path: '/proxy/certificates?upload=1',
    icon: <Upload {...iconProps} />,
    keywords: ['certificate', 'cert', 'upload', 'tls', 'ssl', '证书', '上传'],
    adminOnly: true,
  },
  {
    id: 'action-create-template',
    label: '新建配置模板',
    description: '订阅客户端模板',
    group: '快捷操作',
    scope: 'page',
    path: '/subscriptions/templates/new',
    icon: <Plus {...iconProps} />,
    keywords: ['template', 'mihomo', 'sing-box', 'clash', 'surge', 'new', '模板'],
    adminOnly: true,
  },
  {
    id: 'action-public-status-settings',
    label: '公开状态页编排',
    description: '发布节点、分组与别名顺序',
    group: '快捷操作',
    scope: 'page',
    path: '/nodes/public-status',
    icon: <Globe {...iconProps} />,
    keywords: ['public', 'status', 'publish', 'arrange', '公开', '状态页', '编排'],
    adminOnly: true,
  },
  {
    id: 'action-open-public-status',
    label: '打开公开状态页',
    description: '前往对外节点状态页',
    group: '快捷操作',
    scope: 'page',
    path: '/',
    icon: <ExternalLink {...iconProps} />,
    keywords: ['public', 'status', 'open', '查看', '公开状态页'],
  },
  {
    id: 'action-toggle-theme',
    label: '切换浅色 / 深色模式',
    description: '调整当前界面明暗外观',
    group: '快捷操作',
    scope: 'page',
    path: '#action:toggle-theme',
    actionKind: 'toggle-theme',
    icon: <SunMoon {...iconProps} />,
    keywords: ['theme', 'dark', 'light', 'appearance', '深色', '浅色', '暗黑', '主题'],
  },
  {
    id: 'action-cycle-palette',
    label: '切换主题调色板',
    description: '在四套语义调色板间切换',
    group: '快捷操作',
    scope: 'page',
    path: '#action:cycle-palette',
    actionKind: 'cycle-palette',
    icon: <Palette {...iconProps} />,
    keywords: [
      'palette',
      'color',
      'emerald',
      'cobalt',
      'iris',
      'nordic',
      '翠脉新生',
      '钴蓝智控',
      '鸢尾星云',
      '北欧岩灰',
      '调色板',
      '配色',
    ],
  },
  {
    id: 'action-change-password',
    label: '修改当前账号密码',
    description: '账户安全',
    group: '快捷操作',
    scope: 'page',
    path: '#action:change-password',
    actionKind: 'change-password',
    icon: <LockKeyhole {...iconProps} />,
    keywords: ['password', 'account', 'security', '修改密码', '密码', '账号'],
  },
  {
    id: 'action-passkeys',
    label: '管理通行密钥',
    description: '系统设置 / 安全',
    group: '快捷操作',
    scope: 'page',
    path: '/settings?tab=security',
    icon: <KeyRound {...iconProps} />,
    keywords: ['passkey', 'webauthn', 'security', '2fa', '安全', '密钥'],
  },
  {
    id: 'action-sessions',
    label: '查看登录会话',
    description: '系统设置 / 会话',
    group: '快捷操作',
    scope: 'page',
    path: '/settings?tab=sessions',
    icon: <KeyRound {...iconProps} />,
    keywords: ['session', 'device', 'login', '会话', '登录'],
  },

  // Primary & Proxy/Subscription Pages
  {
    id: 'nav-overview',
    label: '总览',
    description: '主要',
    group: '页面导航',
    scope: 'page',
    path: '/overview',
    icon: <LayoutGrid {...iconProps} />,
    keywords: ['overview', 'dashboard', 'home', '首页'],
  },
  {
    id: 'nav-nodes',
    label: '节点',
    description: '主要',
    group: '页面导航',
    scope: 'page',
    path: '/nodes',
    icon: <Server {...iconProps} />,
    keywords: ['nodes', 'vps', 'nat', 'server', '服务器'],
  },
  {
    id: 'nav-proxy-services',
    label: '代理服务',
    description: '代理',
    group: '页面导航',
    scope: 'page',
    path: '/proxy/services',
    icon: <Waypoints {...iconProps} />,
    keywords: [
      'proxy',
      'service',
      'inbound',
      'vless',
      'hysteria2',
      'tuic',
      'shadowsocks',
      'socks5',
      'http',
    ],
  },
  {
    id: 'nav-proxy-relays',
    label: '中转线路',
    description: '代理',
    group: '页面导航',
    scope: 'page',
    path: '/proxy/relays',
    icon: <ArrowRightLeft {...iconProps} />,
    keywords: ['relay', 'realm', 'route', 'forward'],
  },
  {
    id: 'nav-proxy-presets',
    label: '协议配置',
    description: '代理',
    group: '页面导航',
    scope: 'page',
    path: '/proxy/protocol-presets',
    icon: <SlidersHorizontal {...iconProps} />,
    keywords: ['preset', 'protocol', 'reality', 'vless'],
  },
  {
    id: 'nav-proxy-certificates',
    label: '证书管理',
    description: '代理',
    group: '页面导航',
    scope: 'page',
    path: '/proxy/certificates',
    icon: <ShieldCheck {...iconProps} />,
    keywords: ['certificate', 'cert', 'tls', 'ssl', 'acme'],
  },
  {
    id: 'nav-proxy-outbounds',
    label: '出口配置',
    description: '代理',
    group: '页面导航',
    scope: 'page',
    path: '/proxy/outbounds',
    icon: <Network {...iconProps} />,
    keywords: ['outbound', 'exit', 'route', 'warp'],
  },
  {
    id: 'nav-subscriptions',
    label: '订阅',
    description: '主要',
    group: '页面导航',
    scope: 'page',
    path: '/subscriptions',
    icon: <Rss {...iconProps} />,
    keywords: ['subscriptions', 'members', 'sub', '订阅用户'],
  },
  {
    id: 'nav-subscription-rules',
    label: '分发规则',
    description: '订阅',
    group: '页面导航',
    scope: 'page',
    path: '/subscriptions/rules',
    icon: <GitBranch {...iconProps} />,
    keywords: ['rules', 'distribution', 'dispatch'],
  },
  {
    id: 'nav-subscription-templates',
    label: '配置模板',
    description: '订阅',
    group: '页面导航',
    scope: 'page',
    path: '/subscriptions/templates',
    icon: <FileCode2 {...iconProps} />,
    keywords: ['templates', 'mihomo', 'sing-box', 'loon', 'shadowrocket', 'surge', 'stash'],
  },
  {
    id: 'nav-subscription-recovery',
    label: '恢复核对',
    description: '订阅',
    group: '页面导航',
    scope: 'page',
    path: '/subscriptions/recovery',
    icon: <RotateCcw {...iconProps} />,
    keywords: ['recovery', 'reconcile', 'sync'],
    manageOnly: true,
  },

  // Operations & Management
  {
    id: 'nav-tasks',
    label: '任务中心',
    description: '运维',
    group: '运维与管理',
    scope: 'page',
    path: '/operations/tasks',
    icon: <ListTodo {...iconProps} />,
    keywords: ['tasks', 'jobs', 'queue', 'operations', '运维'],
  },
  {
    id: 'nav-audit-logs',
    label: '审计日志',
    description: '运维',
    group: '运维与管理',
    scope: 'page',
    path: '/operations/audit-logs',
    icon: <ScrollText {...iconProps} />,
    keywords: ['audit', 'logs', 'history'],
    adminOnly: true,
  },
  {
    id: 'nav-users',
    label: '用户与角色',
    description: '管理',
    group: '运维与管理',
    scope: 'page',
    path: '/users',
    icon: <Users {...iconProps} />,
    keywords: ['users', 'roles', 'rbac', 'accounts'],
  },
  {
    id: 'nav-alerts',
    label: '通知与告警',
    description: '管理',
    group: '运维与管理',
    scope: 'page',
    path: '/notification-settings',
    icon: <BellRing {...iconProps} />,
    keywords: ['alerts', 'notifications', 'telegram', 'webhook', 'bark', 'smtp'],
    adminOnly: true,
  },
  {
    id: 'nav-settings',
    label: '系统设置',
    description: '管理',
    group: '运维与管理',
    scope: 'page',
    path: '/settings',
    icon: <Settings {...iconProps} />,
    keywords: ['settings', 'config', 'backup', 's3'],
  },
];

export function getVisibleScopes(role: ConsoleRole): ScopeOption[] {
  return SCOPE_OPTIONS.filter((scope) => !scope.adminOnly || role === 'admin');
}

export function getLocalCommands(role: ConsoleRole): ConsoleCommand[] {
  return STATIC_COMMANDS.filter(
    (item) => (!item.adminOnly || role === 'admin') && (!item.manageOnly || role !== 'viewer'),
  );
}

export function entityToCommand(item: SearchItem, role: ConsoleRole = 'viewer'): ConsoleCommand {
  const id = encodeURIComponent(item.id);
  const nameQuery = encodeURIComponent(item.name);
  const meta: Record<
    SearchItem['kind'],
    { group: string; path: string; icon: ReactNode; fallbackDetail?: string }
  > = {
    node: { group: '节点', path: `/nodes/${id}`, icon: <Server {...iconProps} /> },
    service: {
      group: '代理服务',
      path: `/proxy/services?service=${id}`,
      icon: <Waypoints {...iconProps} />,
    },
    relay: {
      group: '中转线路',
      path: `/proxy/relays?route=${id}`,
      icon: <ArrowRightLeft {...iconProps} />,
    },
    preset: {
      group: '协议配置',
      path: `/proxy/protocol-presets/${id}/edit`,
      icon: <SlidersHorizontal {...iconProps} />,
      fallbackDetail: '协议预设',
    },
    outbound: {
      group: '出口配置',
      path: `/proxy/outbounds/${id}/edit`,
      icon: <Network {...iconProps} />,
      fallbackDetail: '出口配置',
    },
    certificate: {
      group: '集中证书',
      path: `/proxy/certificates?cert=${id}`,
      icon: <ShieldCheck {...iconProps} />,
      fallbackDetail: '集中证书',
    },
    template: {
      group: '配置模板',
      path:
        role === 'admin'
          ? `/subscriptions/templates/${id}/edit`
          : `/subscriptions/templates?q=${nameQuery}`,
      icon: <FileCode2 {...iconProps} />,
      fallbackDetail: '订阅模板',
    },
    rule: {
      group: '分发规则',
      path: `/subscriptions/rules?q=${nameQuery}`,
      icon: <GitBranch {...iconProps} />,
      fallbackDetail: '分发规则',
    },
    member: {
      group: '订阅成员',
      path: `/subscriptions/members/${id}`,
      icon: <User {...iconProps} />,
      fallbackDetail: '订阅成员',
    },
  };
  const target = meta[item.kind];
  return {
    id: `entity:${item.kind}:${item.id}`,
    label: item.name,
    description: item.detail || target.fallbackDetail,
    group: target.group,
    scope: item.kind,
    path: target.path,
    icon: target.icon,
    skipFilter: true,
  };
}

const NODE_SUBTAB_TARGETS = [
  { tab: 'overview', label: '概览', keywords: ['overview', '概览'] },
  { tab: 'engines', label: '引擎与服务', keywords: ['engines', 'services', '引擎', '服务'] },
  { tab: 'metrics', label: '指标监控', keywords: ['metrics', 'monitoring', '指标', '监控'] },
  { tab: 'tasks', label: '任务记录', keywords: ['tasks', '任务'] },
  { tab: 'settings', label: '节点设置', keywords: ['settings', '设置'] },
] as const;

const kbdBaseClass =
  'h-5.5 min-w-5.5 items-center justify-center rounded-[calc(var(--radius-control)-7px)] border border-border bg-surface-muted px-1.5 font-mono text-(length:--text-xs) leading-none font-normal text-text-secondary tabular-nums';
const kbdClass = `inline-flex ${kbdBaseClass}`;

export default function CommandPalette({
  role,
  owner,
  onChangePassword,
}: {
  role: ConsoleRole;
  owner: string;
  onChangePassword?: () => void;
}) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const [scope, setScope] = useState<SearchScope>('all');
  const [retryNonce, setRetryNonce] = useState(0);
  const [shortcutHint, setShortcutHint] = useState('Ctrl K');
  const [recentVisits, setRecentVisits] = useState<RecentVisit[]>([]);
  const [remote, setRemote] = useState<{
    term: string;
    items: ConsoleCommand[];
    failed?: boolean;
  } | null>(null);
  const [, report] = useToastFeedback('error', 'console-search');
  const opener = useRef<HTMLButtonElement>(null);
  const field = useRef<HTMLInputElement>(null);
  const destination = useRef<string | null>(null);
  const pendingAction = useRef<(() => void) | null>(null);
  const navigate = useNavigate();
  const location = useLocation();
  const { dark, toggleTheme } = useTheme();
  const { palette, selectPalette } = usePalette();

  const term = query.trim();

  useEffect(() => {
    if (typeof navigator !== 'undefined' && /Mac|iPhone|iPad|iPod/i.test(navigator.userAgent)) {
      setShortcutHint('⌘K');
    }
  }, []);

  const changeOpen = useCallback(
    (value: boolean) => {
      setOpen(value);
      if (value) {
        setRecentVisits(getRecentVisits(owner, role));
      } else {
        setQuery('');
        setScope('all');
        setRemote(null);
        report('');
      }
    },
    [owner, report, role],
  );

  useEffect(() => {
    const shortcut = (event: KeyboardEvent) => {
      if (
        event.key.toLowerCase() !== 'k' ||
        !(event.metaKey || event.ctrlKey) ||
        event.shiftKey ||
        event.altKey ||
        event.isComposing ||
        event.repeat
      )
        return;
      if (!open && document.querySelector('[role="dialog"][data-state="open"]')) return;
      event.preventDefault();
      changeOpen(!open);
    };
    document.addEventListener('keydown', shortcut);
    return () => document.removeEventListener('keydown', shortcut);
  }, [open, changeOpen]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: retryNonce intentionally retriggers failed remote entity search.
  useEffect(() => {
    if (!open || !term) return;
    const controller = new AbortController();
    const timer = setTimeout(() => {
      void searchEntities(term, controller.signal)
        .then((r) => {
          if (!controller.signal.aborted) {
            report('');
            const baseItems = r.items.map((item) => entityToCommand(item, role));
            const matchedNodes = r.items.filter((item) => item.kind === 'node');
            const nodeSubtabs: ConsoleCommand[] =
              matchedNodes.length > 0 && matchedNodes.length <= 2
                ? matchedNodes.flatMap((nodeItem) =>
                    NODE_SUBTAB_TARGETS.filter(
                      (target) =>
                        target.tab === 'engines' ||
                        target.tab === 'metrics' ||
                        target.tab === 'settings',
                    ).map((meta) => ({
                      id: `entity:node-sub:${nodeItem.id}:${meta.tab}`,
                      label: `${nodeItem.name} / ${meta.label}`,
                      description: '节点子页直达',
                      group: '节点子页直达',
                      scope: 'node' as const,
                      path: `/nodes/${encodeURIComponent(nodeItem.id)}?tab=${meta.tab}`,
                      icon: <Server {...iconProps} />,
                      skipFilter: true,
                    })),
                  )
                : [];
            setRemote({ term, items: [...baseItems, ...nodeSubtabs] });
          }
        })
        .catch(() => {
          if (!controller.signal.aborted) {
            setRemote({ term, items: [], failed: true });
            report('实体搜索失败，请稍后重试。');
          }
        });
    }, 180);
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [open, term, retryNonce, report, role]);

  const scopes = useMemo(() => getVisibleScopes(role), [role]);
  const activeScope: SearchScope = scopes.some((s) => s.id === scope) ? scope : 'all';

  const currentNodeId = useMemo(() => {
    const match = /^\/nodes\/([^/]+)$/.exec(location.pathname);
    if (!match || match[1] === 'public-status') return '';
    return decodeURIComponent(match[1]);
  }, [location.pathname]);

  const recentCommands = useMemo<ConsoleCommand[]>(
    () =>
      recentVisits.map((visit) => ({
        id: `recent:${visit.path}`,
        label: visit.label,
        description: visit.description ?? visit.path,
        group: '最近访问',
        scope: 'page',
        path: visit.path,
        icon: <History {...iconProps} />,
      })),
    [recentVisits],
  );

  const localCommands = useMemo(() => {
    const nextPaletteIndex =
      (PALETTES.findIndex((p) => p.value === palette.value) + 1) % PALETTES.length;
    const nextPalette = PALETTES[nextPaletteIndex] ?? PALETTES[0];
    const base = getLocalCommands(role).map((item) => {
      if (item.actionKind === 'toggle-theme') {
        return {
          ...item,
          description: dark ? '当前：深色，切换为浅色' : '当前：浅色，切换为深色',
        };
      }
      if (item.actionKind === 'cycle-palette') {
        return {
          ...item,
          description: `当前：${palette.label}，切换为 ${nextPalette.label}`,
        };
      }
      return item;
    });
    if (!currentNodeId) return base;
    const nodeTabCommands: ConsoleCommand[] = NODE_SUBTAB_TARGETS.map((target) => ({
      id: `node-current-${target.tab}`,
      label: `当前节点 / ${target.label}`,
      description: `切换至「${target.label}」子页`,
      group: '当前节点子页',
      scope: 'page',
      path: `/nodes/${encodeURIComponent(currentNodeId)}?tab=${target.tab}`,
      icon: <Server {...iconProps} />,
      keywords: ['node', 'tab', ...target.keywords],
    }));
    return [...nodeTabCommands, ...base];
  }, [role, dark, palette.value, palette.label, currentNodeId]);

  const matchedLocal = useMemo(
    () => localCommands.filter((item) => matchesCommandQuery(item, term)),
    [localCommands, term],
  );
  const remoteItems = useMemo(
    () => (term && remote?.term === term ? remote.items : []),
    [term, remote],
  );
  const remotePending = Boolean(open && term && remote?.term !== term);
  const remoteFailed = Boolean(term && remote?.term === term && remote.failed);

  // When searching, surface matched remote entities first; when idle, show recent visits + curated quick actions/pages.
  const allMatched = useMemo(
    () => (term ? [...remoteItems, ...matchedLocal] : [...recentCommands, ...localCommands]),
    [term, remoteItems, matchedLocal, recentCommands, localCommands],
  );

  const scopeCounts = useMemo<Record<SearchScope, number>>(
    () => ({
      all: allMatched.length,
      page: (term ? matchedLocal : [...recentCommands, ...localCommands]).length,
      node: remoteItems.filter((item) => item.scope === 'node').length,
      service: remoteItems.filter((item) => item.scope === 'service').length,
      relay: remoteItems.filter((item) => item.scope === 'relay').length,
      preset: remoteItems.filter((item) => item.scope === 'preset').length,
      outbound: remoteItems.filter((item) => item.scope === 'outbound').length,
      certificate: remoteItems.filter((item) => item.scope === 'certificate').length,
      template: remoteItems.filter((item) => item.scope === 'template').length,
      rule: remoteItems.filter((item) => item.scope === 'rule').length,
      member: remoteItems.filter((item) => item.scope === 'member').length,
    }),
    [allMatched.length, term, matchedLocal, recentCommands, localCommands, remoteItems],
  );

  const visibleItems = useMemo(
    () =>
      activeScope === 'all' ? allMatched : allMatched.filter((item) => item.scope === activeScope),
    [allMatched, activeScope],
  );

  const commandById = useMemo(
    () => new Map(visibleItems.map((item) => [item.id, item])),
    [visibleItems],
  );

  const prompt =
    role === 'admin'
      ? '搜索页面、操作、节点、服务、中转、预设、出口、证书、模板或成员'
      : '搜索页面、操作、节点、服务、中转、预设、出口、证书或模板';

  const handleSelect = useCallback(
    (item: CommandItem) => {
      const target = commandById.get(item.id);
      if (!target) return;
      if (target.actionKind === 'toggle-theme') {
        pendingAction.current = () => {
          const trigger = opener.current ?? document.body;
          toggleTheme(dark ? 'light' : 'dark', 'reveal', trigger);
        };
      } else if (target.actionKind === 'cycle-palette') {
        pendingAction.current = () => {
          const idx = PALETTES.findIndex((p) => p.value === palette.value);
          const next = PALETTES[(idx + 1) % PALETTES.length];
          if (next) selectPalette(next.value);
        };
      } else if (target.actionKind === 'change-password') {
        pendingAction.current = () => {
          if (onChangePassword) onChangePassword();
          else void navigate('/settings?tab=security');
        };
      } else {
        destination.current = target.path;
      }
      changeOpen(false);
    },
    [
      commandById,
      changeOpen,
      toggleTheme,
      dark,
      palette.value,
      selectPalette,
      onChangePassword,
      navigate,
    ],
  );

  const handleInputKeyDown = useCallback(
    (event: ReactKeyboardEvent<HTMLInputElement>) => {
      if (event.key !== 'Tab') return;
      event.preventDefault();
      const idx = scopes.findIndex((s) => s.id === activeScope);
      const next = scopes[(idx + (event.shiftKey ? -1 : 1) + scopes.length) % scopes.length];
      if (next) setScope(next.id);
    },
    [scopes, activeScope],
  );

  const statusBar = remotePending ? (
    <div
      role="status"
      aria-live="polite"
      className="flex items-center justify-between gap-2 px-4 py-2 text-(length:--text-xs) text-text-secondary"
    >
      <span>
        {role === 'admin' ? '正在检索节点、服务、中转与成员…' : '正在检索节点、服务与中转…'}
      </span>
    </div>
  ) : remoteFailed ? (
    <div
      role="status"
      aria-live="polite"
      className="flex items-center justify-between gap-3 px-4 py-2 text-(length:--text-xs) text-(--status-negative-text)"
    >
      <span className="truncate">远端实体搜索暂不可用，当前仅显示本地页面与操作</span>
      <button
        type="button"
        className="shrink-0 cursor-pointer font-medium text-(--accent-strong) underline underline-offset-2"
        onClick={() => {
          setRemote(null);
          setRetryNonce((n) => n + 1);
          field.current?.focus();
        }}
      >
        重试
      </button>
    </div>
  ) : null;

  const activeScopeLabel = scopes.find((s) => s.id === activeScope)?.label ?? '实体';

  return (
    <Dialog open={open} onOpenChange={changeOpen}>
      <DialogTrigger asChild>
        <button
          ref={opener}
          type="button"
          aria-label="搜索控制台"
          title="搜索控制台 (Ctrl / ⌘ + K)"
          aria-keyshortcuts="Control+k Meta+k"
          aria-haspopup="dialog"
          className="relative inline-flex size-(--control-height-md) shrink-0 cursor-pointer items-center justify-center rounded-(--radius-control) border border-border bg-(--button-secondary-background) p-0 text-foreground transition-colors duration-(--duration-fast) ease-(--ease-standard) hover:border-(--border-strong) hover:bg-surface-muted active:border-accent active:bg-(--accent-subtle) data-[state=open]:border-(--border-strong) data-[state=open]:bg-surface-muted motion-reduce:transition-none lg:w-56 lg:justify-between lg:gap-2.5 lg:px-3"
        >
          <span className="flex min-w-0 items-center gap-2">
            <Search size={16} strokeWidth={1.75} aria-hidden="true" className="shrink-0" />
            <span className="hidden truncate text-(length:--text-sm) text-text-secondary lg:inline">
              搜索控制台
            </span>
          </span>
          <kbd className={`${kbdBaseClass} hidden lg:inline-flex`}>{shortcutHint}</kbd>
        </button>
      </DialogTrigger>
      <DialogContent
        title="搜索控制台"
        bare
        placement="top"
        aria-describedby={undefined}
        className="[--dialog-width:38rem]"
        onOpenAutoFocus={(event) => {
          event.preventDefault();
          field.current?.focus();
        }}
        onCloseAutoFocus={(event) => {
          event.preventDefault();
          const action = pendingAction.current;
          pendingAction.current = null;
          if (action) {
            action();
            return;
          }
          const path = destination.current;
          destination.current = null;
          if (path) {
            void Promise.resolve(navigate(path)).then(() =>
              document.getElementById('panel-content')?.focus({ preventScroll: true }),
            );
          } else opener.current?.focus({ preventScroll: true });
        }}
      >
        <ArcCommandPalette
          items={visibleItems}
          query={query}
          onQueryChange={setQuery}
          onSelect={handleSelect}
          onClose={() => changeOpen(false)}
          onInputKeyDown={handleInputKeyDown}
          inputRef={field}
          resetKey={activeScope}
          label={prompt}
          placeholder={prompt}
          maxLength={64}
          loading={remotePending}
          captureShortcut={false}
          showShortcutBadge={false}
          showGroupCounts
          preserveGroupOrder
          animateEntry={false}
          headerExtra={
            <div
              role="tablist"
              aria-label="搜索范围"
              className="flex items-center gap-1.5 overflow-x-auto px-3 py-2"
            >
              {scopes.map((option) => {
                const selected = option.id === activeScope;
                const count = scopeCounts[option.id];
                const showCount =
                  count > 0 && (Boolean(term) || option.id === 'all' || option.id === 'page');
                return (
                  <button
                    key={option.id}
                    type="button"
                    role="tab"
                    aria-selected={selected}
                    className={`inline-flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-full px-2.5 text-(length:--text-xs) font-medium transition-colors duration-(--duration-fast) ease-(--ease-standard) motion-reduce:transition-none ${
                      selected
                        ? 'bg-(--nav-selected) text-(--nav-selected-text)'
                        : 'bg-transparent text-text-secondary hover:bg-surface-muted hover:text-foreground'
                    }`}
                    onClick={() => {
                      setScope(option.id);
                      field.current?.focus();
                    }}
                  >
                    <span>{option.label}</span>
                    {showCount ? <span className="tabular-nums opacity-85">{count}</span> : null}
                  </button>
                );
              })}
            </div>
          }
          statusBar={statusBar}
          footer={
            <div className="flex items-center justify-between gap-3">
              <div className="flex flex-wrap items-center gap-3.5">
                <span className="inline-flex items-center gap-1.5">
                  <kbd className={kbdClass}>↑</kbd>
                  <kbd className={kbdClass}>↓</kbd>
                  <span>选择</span>
                </span>
                <span className="inline-flex items-center gap-1.5">
                  <kbd className={kbdClass}>↵</kbd>
                  <span>打开</span>
                </span>
                <span className="inline-flex items-center gap-1.5">
                  <kbd className={kbdClass}>Tab</kbd>
                  <span>切换范围</span>
                </span>
                <span className="inline-flex items-center gap-1.5">
                  <kbd className={kbdClass}>Esc</kbd>
                  <span>关闭</span>
                </span>
              </div>
              <span className="shrink-0 text-text-secondary tabular-nums">
                共 {visibleItems.length} 项
              </span>
            </div>
          }
          renderEmpty={(trimmed) => {
            const isEntityScopeIdle = !trimmed && activeScope !== 'all' && activeScope !== 'page';
            return (
              <>
                <span>
                  <SearchX size={20} strokeWidth={1.75} aria-hidden="true" />
                </span>
                <strong>
                  {isEntityScopeIdle ? `输入关键词检索${activeScopeLabel}` : '没有匹配结果'}
                </strong>
                <small>
                  {isEntityScopeIdle
                    ? '支持按名称、ID 或关联节点筛选'
                    : '可尝试更换关键词或切换回「全部」范围'}
                </small>
                {trimmed || activeScope !== 'all' ? (
                  <div className="mt-2 flex flex-wrap items-center justify-center gap-2">
                    {activeScope !== 'all' ? (
                      <Button
                        variant="secondary"
                        size="sm"
                        onClick={() => {
                          setScope('all');
                          field.current?.focus();
                        }}
                      >
                        查看全部范围
                      </Button>
                    ) : null}
                    {trimmed ? (
                      <Button
                        variant="secondary"
                        size="sm"
                        onClick={() => {
                          setQuery('');
                          field.current?.focus();
                        }}
                      >
                        清空搜索
                      </Button>
                    ) : null}
                  </div>
                ) : null}
              </>
            );
          }}
        />
      </DialogContent>
    </Dialog>
  );
}
