import {
  BellRing,
  Check,
  Ellipsis,
  LayoutGrid,
  ListTodo,
  Rss,
  Server,
  Settings,
  Users,
  Waypoints,
} from 'lucide-react';
import { motion, useMotionTemplate, useReducedMotion, useSpring } from 'motion/react';
import { type Ref, useId, useLayoutEffect, useRef, useState } from 'react';
import { Avatar } from '@/components/arc/avatar/avatar';
import { Button } from '@/components/arc/button/button';
import { motionTokens } from '@/components/arc/lib/motion-tokens';
import { Tooltip } from '@/components/arc/tooltip/tooltip';
import { GlassDock, type GlassDockItem } from '@/components/glass-dock/GlassDock';
import { PALETTES, usePalette } from '@/hooks/use-palette';

export const navigationGroups = [
  {
    label: '主要',
    items: [
      { label: '总览', icon: LayoutGrid, path: '/overview' },
      { label: '节点', icon: Server, path: '/nodes' },
      { label: '代理', icon: Waypoints, path: '/proxy' },
      { label: '订阅', icon: Rss, path: '/subscriptions' },
    ],
  },
  {
    label: '管理',
    items: [
      { label: '运维', icon: ListTodo, path: '/operations' },
      { label: '用户与角色', icon: Users, path: '/users' },
      { label: '通知与告警', icon: BellRing, path: '/notification-settings', adminOnly: true },
      { label: '系统设置', icon: Settings, path: '/settings' },
    ],
  },
];

export function getActiveMenu(pathname: string) {
  return navigationGroups
    .flatMap((group) => group.items)
    .find((item) => pathname === item.path || pathname.startsWith(`${item.path}/`));
}

interface PanelNavigationProps {
  admin: boolean;
  pathname: string;
  expanded?: boolean;
  onNavigate: (path: string) => Promise<void>;
}

export default function PanelNavigation({
  admin,
  pathname,
  expanded = false,
  onNavigate,
}: PanelNavigationProps) {
  const activeMenu = getActiveMenu(pathname);
  const activePath = activeMenu?.adminOnly && !admin ? undefined : activeMenu?.path;
  const container = useRef<HTMLDivElement>(null);
  const activeRow = useRef<HTMLLIElement>(null);
  const previousPath = useRef(activePath);
  const reduced = useReducedMotion();
  const y = useSpring(0, motionTokens.spring.responsive);
  const [height, setHeight] = useState(0);
  const clipPath = useMotionTemplate`inset(${y}px 0 calc(100% - ${y}px - ${height}px) 0 round var(--radius-pill))`;

  useLayoutEffect(() => {
    const root = container.current;
    const row = activeRow.current;
    if (!root || !row) {
      setHeight(0);
      return;
    }
    const measure = (animate: boolean) => {
      const target = row.getBoundingClientRect();
      if (!target.height) return;
      const nextY = target.top - root.getBoundingClientRect().top;
      setHeight(target.height);
      if (reduced || !animate) y.jump(nextY);
      else y.set(nextY);
    };
    const pathChanged = previousPath.current !== activePath;
    previousPath.current = activePath;
    measure(pathChanged);
    // Keep the mask and background aligned when the mobile menu opens, sidebar toggles, or viewport changes.
    let firstResize = true;
    const observer = new ResizeObserver(() => {
      if (firstResize) {
        firstResize = false;
        return;
      }
      measure(false);
    });
    observer.observe(root);
    observer.observe(row);
    return () => observer.disconnect();
  }, [activePath, reduced, y]);

  const renderGroups = (overlay: boolean) =>
    navigationGroups.map((group) => (
      <div key={group.label}>
        <p className="sr-only">{group.label}</p>
        <ul className="space-y-1">
          {group.items
            .filter((item) => !item.adminOnly || admin)
            .map((item) => {
              const content = (
                <span className="flex min-w-0 items-center gap-3 text-left">
                  <item.icon size={21} strokeWidth={1.8} className="shrink-0" aria-hidden="true" />
                  <span className={expanded ? 'truncate' : 'sr-only'}>{item.label}</span>
                </span>
              );
              const navButton = (
                <Button
                  variant="ghost"
                  className={`h-13 w-full overflow-hidden rounded-full! border-0! text-(--navigation-foreground)! hover:bg-(--navigation-hover)! active:bg-(--navigation-hover)! aria-[current=page]:bg-transparent! ${expanded ? 'justify-start! px-4!' : 'p-0!'}`}
                  aria-label={item.label}
                  aria-current={activePath === item.path ? 'page' : undefined}
                  data-route-intent={item.path}
                  onClick={() => onNavigate(item.path)}
                >
                  {content}
                </Button>
              );
              return (
                <li
                  key={item.path}
                  ref={!overlay && activePath === item.path ? activeRow : undefined}
                  className="flex"
                >
                  {overlay ? (
                    <div
                      className={`flex h-13 w-full items-center overflow-hidden font-medium text-(--brand-ink) ${
                        expanded ? 'justify-start px-4' : 'justify-center'
                      }`}
                    >
                      {content}
                    </div>
                  ) : expanded ? (
                    navButton
                  ) : (
                    <Tooltip content={item.label} side="right">
                      {navButton}
                    </Tooltip>
                  )}
                </li>
              );
            })}
        </ul>
      </div>
    ));

  return (
    <nav aria-label="主导航" className="flex-1 overflow-y-auto px-3 pb-6 lg:-mt-4 lg:pt-4">
      <div ref={container} className={`relative isolate mx-auto ${expanded ? '' : 'max-w-13'}`}>
        <motion.div
          aria-hidden="true"
          className="pointer-events-none absolute inset-x-0 top-0 rounded-full bg-(image:--brand-gradient) shadow-(--navigation-active-shadow)"
          style={{ y, height }}
        />
        <div className="relative space-y-1">{renderGroups(false)}</div>
        {/* The dark copy is clipped by the very same position as the moving background.
            No route-driven color switch or animation-completion timer is involved. */}
        <motion.div
          aria-hidden="true"
          className="pointer-events-none absolute inset-0 space-y-1"
          style={{ clipPath, visibility: height ? 'visible' : 'hidden' }}
        >
          {renderGroups(true)}
        </motion.div>
      </div>
    </nav>
  );
}

export function isManagementPath(pathname: string): boolean {
  const activePath = getActiveMenu(pathname)?.path;
  return navigationGroups[1].items.some(({ path }) => path === activePath);
}

export function MobileDock({
  pathname,
  menuOpen,
  moreButtonRef,
  onNavigate,
  onOpenMenu,
}: {
  pathname: string;
  menuOpen: boolean;
  moreButtonRef?: Ref<HTMLButtonElement>;
  onNavigate: (path: string) => void | Promise<void>;
  onOpenMenu: () => void;
}) {
  const activePath = getActiveMenu(pathname)?.path;
  const managementActive = isManagementPath(pathname);
  const items: GlassDockItem[] = navigationGroups[0].items.map(({ path, label, icon }) => ({
    key: path,
    path,
    label,
    icon,
    active: path === activePath,
    ariaCurrent: path === activePath ? 'page' : undefined,
  }));
  items.push({
    key: '__more__',
    label: '更多',
    icon: Ellipsis,
    active: managementActive,
    ariaLabel: managementActive ? '更多，当前在管理页面' : '更多',
    ariaCurrent: managementActive ? 'true' : undefined,
    ariaHasPopup: 'dialog',
    ariaExpanded: menuOpen,
    buttonRef: moreButtonRef,
  });

  return (
    <div className="pointer-events-none fixed inset-x-0 bottom-[calc(0.75rem+env(safe-area-inset-bottom,0px))] z-40 flex justify-center px-3 lg:hidden">
      <GlassDock
        items={items}
        onSelect={(key) => {
          if (key === '__more__') onOpenMenu();
          else void onNavigate(key);
        }}
        className="pointer-events-auto"
      />
    </div>
  );
}

export function MobileNavigation({ admin, pathname, onNavigate }: PanelNavigationProps) {
  const activePath = getActiveMenu(pathname)?.path;
  const paletteName = useId();
  const { palette, selectPalette } = usePalette();
  return (
    <div className="space-y-5">
      <nav aria-labelledby={`${paletteName}-navigation`}>
        <h2 id={`${paletteName}-navigation`} className="mb-2 font-medium">
          管理导航
        </h2>
        <ul className="grid grid-cols-1 gap-2 min-[360px]:grid-cols-2">
          {navigationGroups[1].items
            .filter((item) => !item.adminOnly || admin)
            .map((item) => (
              <li key={item.path} className="min-w-0">
                <Button
                  variant="ghost"
                  className="min-h-12! w-full justify-start! border-[1px]! border-border! bg-surface! px-2! text-foreground! hover:bg-surface-muted! aria-[current=page]:bg-(--nav-selected)! aria-[current=page]:text-(--nav-selected-text)!"
                  aria-current={activePath === item.path ? 'page' : undefined}
                  data-route-intent={item.path}
                  onClick={() => onNavigate(item.path)}
                >
                  <span className="flex min-w-0 flex-1 items-center gap-2 text-left">
                    <item.icon
                      size={16}
                      strokeWidth={1.75}
                      aria-hidden="true"
                      className="shrink-0"
                    />
                    <span className="flex-1 wrap-anywhere">{item.label}</span>
                    {activePath === item.path && (
                      <Check size={16} aria-hidden="true" className="shrink-0" />
                    )}
                  </span>
                </Button>
              </li>
            ))}
        </ul>
      </nav>
      <fieldset className="m-0 grid min-w-0 grid-cols-2 gap-2 border-0 p-0">
        <legend className="mb-2 font-medium">主题色</legend>
        {PALETTES.map((item) => (
          <label
            key={item.value}
            className="relative flex min-h-11 cursor-pointer items-center gap-2 rounded-(--radius-control) px-2 hover:bg-surface-muted has-checked:bg-surface-muted"
          >
            <input
              type="radio"
              name={paletteName}
              value={item.value}
              checked={palette.value === item.value}
              className="absolute inset-0 size-full cursor-pointer appearance-none rounded-[inherit]"
              onChange={() => selectPalette(item.value)}
            />
            <span
              aria-hidden="true"
              className={`size-4 shrink-0 rounded-full border border-border ${item.swatch}`}
            />
            <span className="flex-1">{item.label}</span>
            {palette.value === item.value && (
              <Check size={16} aria-hidden="true" className="shrink-0" />
            )}
          </label>
        ))}
      </fieldset>
    </div>
  );
}

export function MobileAccountFooter({
  username,
  role,
  pending,
  onChangePassword,
  onSignOut,
}: {
  username: string;
  role: 'admin' | 'operator' | 'viewer';
  pending: boolean;
  onChangePassword: () => void;
  onSignOut: () => Promise<void>;
}) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-3" aria-busy={pending}>
      <div className="flex min-w-0 items-center gap-2">
        <Avatar name={username} aria-hidden="true" className="shrink-0" />
        <div className="min-w-0">
          <p className="truncate font-medium" title={username}>
            {username}
          </p>
          <p className="text-(length:--text-xs) text-text-secondary">
            {{ admin: '管理员', operator: '操作员', viewer: '只读用户' }[role]}
          </p>
        </div>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <Button variant="secondary" size="sm" disabled={pending} onClick={onChangePassword}>
          修改密码
        </Button>
        <Button variant="danger" size="sm" loading={pending} onClick={onSignOut}>
          退出登录
        </Button>
      </div>
    </div>
  );
}
