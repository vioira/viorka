import { Activity, ArrowLeft, KeyRound, PanelLeftClose, PanelLeftOpen } from 'lucide-react';
import { type ReactNode, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Link, useLocation, useMatches, useNavigate } from 'react-router';
import AppearanceSwitch from '@/components/AppearanceSwitch';
import { Button } from '@/components/arc/button/button';
import { Drawer, DrawerContent } from '@/components/arc/drawer/drawer';
import { toolbarIconClassName } from '@/components/arc/toolbar-icon-button/toolbar-icon-button';
import { Tooltip } from '@/components/arc/tooltip/tooltip';
import { UserMenu } from '@/components/arc/user-menu/user-menu';
import { DocumentTitleContext } from '@/hooks/use-document-title';
import { listReturnTarget } from '@/hooks/use-list-return';
import { useSidebarExpanded } from '@/hooks/use-sidebar';
import type { PanelRouteHandle } from '@/router';
import { panelDestination, useRoutePreload } from '@/router/preload';
import { version } from '../../package.json';
import ChangePasswordDialog from './ChangePasswordDialog';
import CommandPalette from './CommandPalette';
import Notifications from './Notifications';
import PanelNavigation, {
  getActiveMenu,
  MobileAccountFooter,
  MobileDock,
  MobileNavigation,
} from './PanelNavigation';
import { recentVisitOwner, recordRecentVisit } from './recent-visits';
import { useContentTransition } from './use-content-transition';

interface PanelLayoutProps {
  session: import('@/api/auth').Session;
  panelName?: string;
  realtime?: boolean;
  children: ReactNode;
  username: string;
  role: 'admin' | 'operator' | 'viewer';
  pending: boolean;
  onSignOut: () => Promise<void>;
}

export default function PanelLayout({
  session,
  panelName = 'Viorka',
  realtime = false,
  children,
  username,
  role,
  pending,
  onSignOut,
}: PanelLayoutProps) {
  const [passwordOpen, setPasswordOpen] = useState(false);
  const [passwordFromMobile, setPasswordFromMobile] = useState(false);
  const [menuOpen, setMenuOpen] = useState(false);
  const [headerScrolled, setHeaderScrolled] = useState(false);
  const { expanded: sidebarExpanded, toggle: toggleSidebar } = useSidebarExpanded();
  const avatarRef = useRef<HTMLButtonElement>(null);
  const moreButtonRef = useRef<HTMLButtonElement>(null);
  const passwordAfterMenu = useRef(false);
  const navigated = useRef(false);
  const location = useLocation();
  const navigate = useNavigate();
  useRoutePreload(role === 'admin');
  const { content, busy } = useContentTransition();
  const activeMenu = getActiveMenu(location.pathname);
  const menuTitle = activeMenu?.label ?? '控制台';
  const handle = useMatches()
    .map((match) => match.handle as PanelRouteHandle | undefined)
    .filter((candidate) => candidate?.headerBreadcrumb)
    .at(-1);
  const showMobileDock = !handle?.hideMobileDock;
  const backTo = handle?.backTo ?? activeMenu?.path ?? '/overview';
  const backTarget = listReturnTarget(location.state?.listReturn, backTo);
  const menuTarget = listReturnTarget(location.state?.listReturn, activeMenu?.path ?? backTo);
  const backLabel = handle?.backLabel ?? menuTitle;

  const [titleOverride, setTitleOverride] = useState<{ key: string; parts: string[] } | null>(null);
  const setOverride = useCallback((key: string, parts: string[] | null) => {
    setTitleOverride((current) => {
      if (parts === null) {
        return current?.key === key ? null : current;
      }
      if (current?.key === key && current.parts.join('\u0000') === parts.join('\u0000')) {
        return current;
      }
      return { key, parts };
    });
  }, []);
  const titleContextValue = useMemo(() => ({ setOverride }), [setOverride]);

  const owner = recentVisitOwner(session);
  const routeDefaultParts = useMemo(() => {
    const path = location.pathname;
    if (path === '/nodes/public-status') return ['公开状态页', '节点'];
    if (path === '/proxy/protocol-presets') return ['协议配置', '代理'];
    if (path === '/proxy/outbounds') return ['出口配置', '代理'];
    if (path === '/proxy/certificates') return ['集中证书', '代理'];
    if (path === '/subscriptions') return ['订阅用户', '订阅'];
    if (path === '/subscriptions/rules') return ['分发规则', '订阅'];
    if (path === '/subscriptions/templates') return ['配置模板', '订阅'];
    if (path === '/subscriptions/recovery') return ['恢复核对', '订阅'];
    if (path === '/operations/tasks') return ['任务中心', '运维'];
    if (path === '/operations/audit-logs') return ['审计日志', '运维'];
    return [menuTitle];
  }, [location.pathname, menuTitle]);

  useEffect(() => {
    const parts =
      titleOverride && titleOverride.key === location.pathname
        ? titleOverride.parts
        : routeDefaultParts;
    document.title = [...parts, panelName].filter(Boolean).join(' - ');
    if (location.pathname !== '/' && !location.pathname.startsWith('/login')) {
      recordRecentVisit(owner, role, {
        path: `${location.pathname}${location.search}`,
        label: parts[0] || menuTitle,
        description: parts.length > 1 ? parts.slice(1).join(' / ') : undefined,
      });
    }
  }, [
    location.pathname,
    location.search,
    menuTitle,
    owner,
    role,
    panelName,
    routeDefaultParts,
    titleOverride,
  ]);

  useEffect(() => {
    const desktop = window.matchMedia('(min-width: 1024px)');
    const updateScrolled = () => setHeaderScrolled(!desktop.matches && window.scrollY > 6);
    const updateViewport = () => {
      if (desktop.matches) setMenuOpen(false);
      updateScrolled();
    };
    updateScrolled();
    desktop.addEventListener('change', updateViewport);
    window.addEventListener('scroll', updateScrolled, { passive: true });
    return () => {
      desktop.removeEventListener('change', updateViewport);
      window.removeEventListener('scroll', updateScrolled);
    };
  }, []);

  useEffect(() => {
    const root = document.documentElement.style;
    root.setProperty(
      '--mobile-dock-offset',
      showMobileDock ? 'calc(5.25rem + env(safe-area-inset-bottom, 0px))' : '0px',
    );
    return () => {
      root.removeProperty('--mobile-dock-offset');
    };
  }, [showMobileDock]);

  // Close the overlay for browser history navigation as well as menu selections.
  // biome-ignore lint/correctness/useExhaustiveDependencies: the location key is the navigation event.
  useEffect(() => {
    setMenuOpen(false);
  }, [location.key]);

  return (
    <div className="relative flex min-h-svh flex-col bg-background font-ui text-(length:--text-sm) text-foreground lg:h-svh lg:flex-row lg:overflow-hidden lg:bg-(image:--workspace-wash)">
      <aside
        className={`hidden shrink-0 flex-col border-r-[1px] border-border bg-transparent transition-[width] duration-(--duration-standard) ease-(--ease-standard) motion-reduce:transition-none lg:flex ${
          sidebarExpanded ? 'lg:w-48' : 'lg:w-23'
        }`}
        aria-label="控制台侧栏"
      >
        <div
          className={`flex h-23.5 shrink-0 items-center ${
            sidebarExpanded ? 'justify-start gap-3 px-4' : 'flex-col justify-center gap-1'
          }`}
        >
          <Link
            to="/overview"
            aria-label={`${panelName} 总览`}
            className="inline-flex shrink-0 rounded-(--radius-control)"
          >
            <img src="/image/viorka.svg" alt="" width="40" height="40" />
          </Link>
          {sidebarExpanded ? (
            <div className="min-w-0">
              <p className="truncate font-medium text-foreground">{panelName}</p>
              <p className="text-(length:--text-xs) text-text-secondary tabular-nums">
                <span className="sr-only">面板版本 </span>v{version}
              </p>
            </div>
          ) : (
            <div>
              <p className="text-(length:--text-xs) text-text-secondary tabular-nums">
                <span className="sr-only">面板版本 </span>v{version}
              </p>
            </div>
          )}
        </div>
        <div className="flex min-h-0 flex-1 flex-col">
          <PanelNavigation
            admin={role === 'admin'}
            pathname={location.pathname}
            expanded={sidebarExpanded}
            onNavigate={async (path) => {
              await navigate(panelDestination(path, role === 'admin'));
              setMenuOpen(false);
              document.getElementById('panel-content')?.focus({ preventScroll: true });
            }}
          />
          <div
            className={`mt-auto flex shrink-0 flex-col gap-2 px-3 pb-5 pt-3 ${
              sidebarExpanded ? 'items-stretch' : 'items-center'
            }`}
            aria-busy={pending}
          >
            <Tooltip content={sidebarExpanded ? '收起侧栏' : '展开侧栏'} side="right">
              <Button
                variant="ghost"
                size="sm"
                className={`overflow-hidden rounded-full! ${sidebarExpanded ? 'w-full justify-start! px-4!' : 'size-9 p-0!'}`}
                aria-label={sidebarExpanded ? '收起侧栏' : '展开侧栏'}
                aria-expanded={sidebarExpanded}
                onClick={toggleSidebar}
              >
                {sidebarExpanded ? (
                  <PanelLeftClose size={17} strokeWidth={1.75} aria-hidden="true" />
                ) : (
                  <PanelLeftOpen size={17} strokeWidth={1.75} aria-hidden="true" />
                )}
                {sidebarExpanded && <span>收起侧栏</span>}
              </Button>
            </Tooltip>
            <div
              className={`min-w-0 ${sidebarExpanded ? 'grid grid-cols-1 px-1' : 'flex justify-center'}`}
            >
              <UserMenu
                ref={avatarRef}
                showName={sidebarExpanded}
                className={sidebarExpanded ? 'w-full justify-between!' : undefined}
                items={[
                  {
                    label: '修改密码',
                    icon: <KeyRound size={16} aria-hidden="true" />,
                    onSelect: () => {
                      setPasswordFromMobile(false);
                      setPasswordOpen(true);
                    },
                  },
                ]}
                user={{
                  name: username,
                  email: '',
                  plan: { admin: '管理员', operator: '操作员', viewer: '只读用户' }[role],
                }}
                align="start"
                showTheme={false}
                onSignOut={onSignOut}
              />
            </div>
          </div>
        </div>
      </aside>
      <ChangePasswordDialog
        session={session}
        open={passwordOpen}
        onOpenChange={setPasswordOpen}
        returnFocus={passwordFromMobile ? moreButtonRef : avatarRef}
      />
      <div className="flex min-h-0 min-w-0 flex-1 flex-col">
        <header
          id="panel-top-header"
          className={`sticky top-0 z-30 flex h-[calc(3.5rem+env(safe-area-inset-top,0px))] shrink-0 items-center justify-between gap-2 border-b-[1px] px-4 max-[390px]:gap-1 max-[390px]:px-3 pt-[env(safe-area-inset-top,0px)] sm:px-6 lg:static lg:z-auto lg:h-auto lg:gap-3 lg:border-b-0 lg:bg-transparent lg:py-3 lg:backdrop-blur-none ${headerScrolled ? 'border-border bg-background supports-backdrop-filter:bg-background/90 supports-backdrop-filter:backdrop-blur-md' : 'border-transparent bg-background'}`}
        >
          <div className="flex min-w-0 flex-1 items-center gap-2.5 max-[390px]:gap-1 lg:flex-wrap lg:gap-x-3 lg:gap-y-2">
            {handle?.headerBreadcrumb ? (
              <>
                <Link
                  to={backTarget.to}
                  state={backTarget.state}
                  aria-label={`返回${backLabel}`}
                  className="inline-grid size-(--control-height-md) shrink-0 place-items-center rounded-(--radius-control) border border-border bg-(--button-secondary-background) text-foreground hover:bg-surface-muted lg:hidden"
                >
                  <ArrowLeft size={16} strokeWidth={1.75} aria-hidden="true" />
                </Link>
                <h1 className="sr-only shrink-0 text-(length:--text-lg) font-medium lg:not-sr-only">
                  <span className="lg:hidden">{menuTitle}</span>
                  <Link
                    to={menuTarget.to}
                    state={menuTarget.state}
                    className="hidden items-center text-text-secondary hover:text-foreground lg:inline-flex"
                  >
                    {menuTitle}
                  </Link>
                </h1>
                <span aria-hidden="true" className="hidden text-text-muted lg:inline">
                  /
                </span>
              </>
            ) : (
              <>
                <Link
                  to="/overview"
                  aria-label={`${panelName} 总览`}
                  className="-mx-2 inline-flex size-11 shrink-0 items-center justify-center rounded-(--radius-control) lg:hidden"
                >
                  <img src="/image/viorka.svg" alt="" width="28" height="28" />
                </Link>
                <h1 className="min-w-0 truncate text-(length:--text-lg) font-medium">
                  {menuTitle}
                </h1>
              </>
            )}
            <div id="panel-header" className="min-w-0 max-w-full flex-1 empty:hidden" />
          </div>
          <div className="flex shrink-0 items-center gap-2 max-[390px]:gap-1">
            <CommandPalette
              key={owner}
              owner={owner}
              role={role}
              onChangePassword={() => {
                setPasswordFromMobile(false);
                setPasswordOpen(true);
              }}
            />
            <AppearanceSwitch hidePaletteOnMobile />
            <Notifications key={session.user.id} session={session} realtime={realtime} />
            <Tooltip content="节点状态" side="bottom" contentClassName="lg:hidden">
              <Link
                to="/"
                aria-label="节点状态"
                className={`${toolbarIconClassName} lg:w-auto lg:grid-flow-col lg:gap-2 lg:px-3.5 lg:font-medium`}
              >
                <Activity size={16} strokeWidth={1.75} aria-hidden="true" />
                <span className="hidden whitespace-nowrap lg:inline">节点状态</span>
              </Link>
            </Tooltip>
          </div>
        </header>
        <main
          id="panel-content"
          aria-busy={busy || undefined}
          tabIndex={-1}
          className="relative min-h-0 min-w-0 flex-1 lg:overflow-y-auto"
        >
          {busy && (
            <div
              role="status"
              className="pointer-events-none sticky top-[calc(3.5rem+env(safe-area-inset-top,0px))] z-20 h-0 lg:top-0"
            >
              <div className="h-0.5 bg-(--accent-strong)" />
              <span className="sr-only">正在切换页面</span>
            </div>
          )}
          <DocumentTitleContext.Provider value={titleContextValue}>
            <div
              ref={content}
              data-panel-page=""
              className="mx-4 space-y-4 pt-3 pb-[calc(max(var(--mobile-dock-offset,0px),env(safe-area-inset-bottom,0px))+1.5rem)] sm:mx-6 sm:space-y-6 sm:pt-6 lg:pt-2 lg:pb-8"
            >
              {children}
            </div>
          </DocumentTitleContext.Provider>
        </main>
      </div>
      {showMobileDock && (
        <MobileDock
          pathname={location.pathname}
          menuOpen={menuOpen}
          moreButtonRef={moreButtonRef}
          onNavigate={async (path) => {
            if (path === location.pathname && !location.search && !location.hash) {
              window.scrollTo(0, 0);
              return;
            }
            await navigate(panelDestination(path, role === 'admin'));
            document.getElementById('panel-content')?.focus({ preventScroll: true });
          }}
          onOpenMenu={() => setMenuOpen(true)}
        />
      )}
      <Drawer open={menuOpen} onOpenChange={setMenuOpen}>
        <DrawerContent
          side="bottom"
          title={panelName}
          titleDetail={`v${version}`}
          aria-describedby={undefined}
          className="mobile-navigation max-h-[min(82dvh,38rem)]! lg:hidden!"
          footer={
            <MobileAccountFooter
              username={username}
              role={role}
              pending={pending}
              onChangePassword={() => {
                passwordAfterMenu.current = true;
                setMenuOpen(false);
              }}
              onSignOut={onSignOut}
            />
          }
          onCloseAutoFocus={(event) => {
            event.preventDefault();
            const desktop = window.matchMedia('(min-width: 1024px)').matches;
            if (passwordAfterMenu.current) {
              passwordAfterMenu.current = false;
              setPasswordFromMobile(!desktop);
              setPasswordOpen(true);
            } else if (navigated.current || desktop || !moreButtonRef.current) {
              document.getElementById('panel-content')?.focus({ preventScroll: true });
              navigated.current = false;
            } else {
              moreButtonRef.current.focus({ preventScroll: true });
            }
          }}
        >
          <MobileNavigation
            admin={role === 'admin'}
            pathname={location.pathname}
            onNavigate={async (path) => {
              navigated.current = true;
              setMenuOpen(false);
              await navigate(panelDestination(path, role === 'admin'));
            }}
          />
        </DrawerContent>
      </Drawer>
    </div>
  );
}
