import { ArrowLeft, KeyRound } from 'lucide-react';
import { type ReactNode, useEffect, useRef, useState } from 'react';
import { Link, useLocation, useMatches, useNavigate } from 'react-router';
import AppearanceSwitch from '@/components/AppearanceSwitch';
import { Drawer, DrawerContent } from '@/components/arc/drawer/drawer';
import { UserMenu } from '@/components/arc/user-menu/user-menu';
import type { PanelRouteHandle } from '@/router';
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
  const avatarRef = useRef<HTMLButtonElement>(null);
  const moreButtonRef = useRef<HTMLButtonElement>(null);
  const passwordAfterMenu = useRef(false);
  const navigated = useRef(false);
  const location = useLocation();
  const navigate = useNavigate();
  const activeMenu = getActiveMenu(location.pathname);
  const menuTitle = activeMenu?.label ?? '控制台';
  const handle = useMatches()
    .map((match) => match.handle as PanelRouteHandle | undefined)
    .filter((candidate) => candidate?.headerBreadcrumb)
    .at(-1);
  const showMobileDock = !handle?.hideMobileDock;
  const backTo = handle?.backTo ?? activeMenu?.path ?? '/overview';
  const backLabel = handle?.backLabel ?? menuTitle;

  useEffect(() => {
    document.title = `${panelName} 控制台`;
  }, [panelName]);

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
        className="hidden shrink-0 flex-col border-r-[1px] border-border bg-transparent lg:flex lg:w-23"
        aria-label="控制台侧栏"
      >
        <div className="flex h-23.5 shrink-0 flex-col items-center justify-center gap-1">
          <Link
            to="/overview"
            aria-label={`${panelName} 总览`}
            className="inline-flex rounded-(--radius-control)"
          >
            <img src="/image/viorka.svg" alt="" width="40" height="40" />
          </Link>
          <div>
            <p className="text-(length:--text-xs) text-text-secondary tabular-nums">
              <span className="sr-only">面板版本 </span>v{version}
            </p>
          </div>
        </div>
        <div className="flex min-h-0 flex-1 flex-col">
          <PanelNavigation
            admin={role === 'admin'}
            pathname={location.pathname}
            onNavigate={async (path) => {
              await navigate(path);
              setMenuOpen(false);
              document.getElementById('panel-content')?.focus({ preventScroll: true });
            }}
          />
          <div className="mt-auto flex shrink-0 justify-center px-4 pb-5 pt-3" aria-busy={pending}>
            <UserMenu
              ref={avatarRef}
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
          className={`sticky top-0 z-30 flex h-[calc(3.5rem+env(safe-area-inset-top,0px))] shrink-0 items-center justify-between gap-2 border-b-[1px] px-4 pt-[env(safe-area-inset-top,0px)] sm:px-6 lg:static lg:z-auto lg:h-auto lg:gap-3 lg:border-b-0 lg:bg-transparent lg:py-3 lg:backdrop-blur-none ${headerScrolled ? 'border-border bg-background supports-backdrop-filter:bg-background/90 supports-backdrop-filter:backdrop-blur-md' : 'border-transparent bg-background'}`}
        >
          <div className="flex min-w-0 flex-1 items-center gap-2.5 lg:flex-wrap lg:gap-x-3 lg:gap-y-2">
            {handle?.headerBreadcrumb ? (
              <>
                <Link
                  to={backTo}
                  aria-label={`返回${backLabel}`}
                  className="inline-grid size-(--control-height-md) shrink-0 place-items-center rounded-(--radius-control) border border-border bg-(--button-secondary-background) text-foreground hover:bg-surface-muted lg:hidden"
                >
                  <ArrowLeft size={16} strokeWidth={1.75} aria-hidden="true" />
                </Link>
                <h1 className="sr-only shrink-0 text-(length:--text-lg) font-medium lg:not-sr-only">
                  <span className="lg:hidden">{menuTitle}</span>
                  <Link
                    to={activeMenu?.path ?? backTo}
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
                  className="inline-flex shrink-0 items-center rounded-(--radius-control) lg:hidden"
                >
                  <img src="/image/viorka.svg" alt="" width="28" height="28" />
                </Link>
                <h1 className="min-w-0 truncate text-(length:--text-lg) font-medium">
                  {menuTitle}
                </h1>
              </>
            )}
            <div
              id="panel-header"
              className="min-w-0 max-w-full flex-1 empty:hidden lg:flex-none"
            />
          </div>
          <div className="flex shrink-0 items-center gap-2">
            <CommandPalette key={session.user.id + role} role={role} />
            <AppearanceSwitch hidePaletteOnMobile />
            <Notifications key={session.user.id} session={session} realtime={realtime} />
          </div>
        </header>
        <main
          id="panel-content"
          tabIndex={-1}
          className="relative min-h-0 min-w-0 flex-1 lg:overflow-y-auto"
        >
          <div className="space-y-6 p-4 max-lg:pb-[calc(max(var(--mobile-dock-offset,0px),env(safe-area-inset-bottom,0px))+1.5rem)] sm:p-6 lg:px-6 lg:pt-2 lg:pb-8">
            {children}
          </div>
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
            await navigate(path);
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
              await navigate(path);
            }}
          />
        </DrawerContent>
      </Drawer>
    </div>
  );
}
