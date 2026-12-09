import { useLayoutEffect, useRef } from 'react';
import { createBrowserRouter, Navigate, Outlet, useLocation } from 'react-router';
import AuthenticatedLayout from '@/layouts/AuthenticatedLayout';
import ProxyLayout from '@/layouts/ProxyLayout';
import SectionLayout from '@/layouts/SectionLayout';
import AcceptInvitationPage from '@/views/accept-invitation';
import AuditLogsPage from '@/views/audit-logs';
import CertificatesPage from '@/views/certificates';
import HomePage from '@/views/home';
import LoginPage from '@/views/login';
import MemberPage from '@/views/member';
import NodeDetailsPage from '@/views/node-details';
import NodesPage from '@/views/nodes';
import NotFoundPage from '@/views/not-found';
import NotificationSettings from '@/views/notification-settings';
import OutboundConfigsPage from '@/views/outbound-configs';
import OutboundEditPage from '@/views/outbound-configs/OutboundEditPage';
import NewProtocolPresetPage from '@/views/protocol-preset-new';
import ProtocolPresetsPage from '@/views/protocol-presets';
import ProxyServicesPage from '@/views/proxy-services';
import PublicStatus from '@/views/public-status';
import RelayRoutesPage from '@/views/relay-routes';
import SettingsPage from '@/views/settings';
import StatusPageSettings from '@/views/status-page-settings';
import SubscriptionsLayout from '@/views/subscriptions';
import MemberDetailPage from '@/views/subscriptions/MemberDetailPage';
import MembersWorkbenchPage from '@/views/subscriptions/MembersWorkbenchPage';
import SubscriptionRecoveryPage from '@/views/subscriptions/SubscriptionRecoveryPage';
import SubscriptionRulesPage from '@/views/subscriptions/SubscriptionRulesPage';
import SubscriptionTemplatesPage from '@/views/subscriptions/SubscriptionTemplatesPage';
import TemplateWorkbenchPage from '@/views/subscriptions/TemplateWorkbenchPage';
import TasksPage from '@/views/tasks';
import UsersPage from '@/views/users';
import { loginLoader, requireSession, revalidateSession } from './auth-loaders';
import { RouteError, RoutePending } from './RouteFeedback';

export interface PanelRouteHandle {
  headerBreadcrumb?: boolean;
  hideMobileDock?: boolean;
  backTo?: string;
  backLabel?: string;
}

function editorHandle(backTo: string, backLabel: string): PanelRouteHandle {
  return { headerBreadcrumb: true, hideMobileDock: true, backTo, backLabel };
}

const presetEditor = editorHandle('/proxy/protocol-presets', '协议配置');
const outboundEditor = editorHandle('/proxy/outbounds', '出口配置');
const templateEditor = editorHandle('/subscriptions/templates', '配置模板');

function RootLayout() {
  const { key, pathname } = useLocation();
  const previousPathname = useRef(pathname);

  useLayoutEffect(() => {
    const { location, preventScrollReset } = router.state;
    if (previousPathname.current === pathname || location.key !== key) return;
    previousPathname.current = pathname;
    if (preventScrollReset) return;

    // The desktop console scrolls its main element. Other views scroll the document.
    document.getElementById('panel-content')?.scrollTo({ top: 0, behavior: 'instant' });
    window.scrollTo({ top: 0, behavior: 'instant' });
  }, [key, pathname]);

  return <Outlet />;
}

export const router = createBrowserRouter([
  {
    Component: RootLayout,
    ErrorBoundary: RouteError,
    HydrateFallback: RoutePending,
    children: [
      { path: '/', Component: PublicStatus },
      { path: '/status', element: <Navigate to="/" replace /> },
      { path: '/status/:nodeId', Component: PublicStatus },
      { path: '/member', Component: MemberPage },
      { path: '/login', loader: loginLoader, Component: LoginPage },
      { path: '/accept-invitation', Component: AcceptInvitationPage },
      {
        loader: requireSession,
        shouldRevalidate: revalidateSession,
        Component: AuthenticatedLayout,
        children: [
          { path: 'overview', Component: HomePage },
          { path: 'nodes', Component: NodesPage },
          {
            path: 'nodes/public-status',
            Component: StatusPageSettings,
            handle: {
              headerBreadcrumb: true,
              hideMobileDock: true,
              backTo: '/nodes',
              backLabel: '节点',
            } satisfies PanelRouteHandle,
          },
          {
            path: 'nodes/:nodeId',
            Component: NodeDetailsPage,
            handle: {
              headerBreadcrumb: true,
              backTo: '/nodes',
              backLabel: '节点',
            } satisfies PanelRouteHandle,
          },
          {
            path: 'proxy',
            Component: ProxyLayout,
            children: [
              { index: true, element: <Navigate to="services" replace /> },
              { path: 'services', Component: ProxyServicesPage },
              { path: 'relays', Component: RelayRoutesPage },
              { path: 'protocol-presets', Component: ProtocolPresetsPage },
              { path: 'certificates', Component: CertificatesPage },
              {
                path: 'protocol-presets/new',
                Component: NewProtocolPresetPage,
                handle: presetEditor,
              },
              {
                path: 'protocol-presets/:presetId/edit',
                Component: NewProtocolPresetPage,
                handle: presetEditor,
              },
              { path: 'outbounds', Component: OutboundConfigsPage },
              {
                path: 'outbounds/new',
                Component: OutboundEditPage,
                handle: outboundEditor,
              },
              {
                path: 'outbounds/:outboundId/edit',
                Component: OutboundEditPage,
                handle: outboundEditor,
              },
            ],
          },
          {
            path: 'operations',
            element: <SectionLayout section="operations" />,
            children: [
              { index: true, element: <Navigate to="tasks" replace /> },
              { path: 'tasks', Component: TasksPage },
              { path: 'audit-logs', Component: AuditLogsPage },
            ],
          },
          {
            path: 'subscriptions',
            Component: SubscriptionsLayout,
            children: [
              { index: true, Component: MembersWorkbenchPage },
              {
                path: 'members/:memberId',
                Component: MemberDetailPage,
                handle: {
                  headerBreadcrumb: true,
                  backTo: '/subscriptions',
                  backLabel: '订阅用户',
                } satisfies PanelRouteHandle,
              },
              { path: 'rules', Component: SubscriptionRulesPage },
              { path: 'templates', Component: SubscriptionTemplatesPage },
              {
                path: 'templates/new',
                Component: TemplateWorkbenchPage,
                handle: templateEditor,
              },
              {
                path: 'templates/:templateId/edit',
                Component: TemplateWorkbenchPage,
                handle: templateEditor,
              },
              { path: 'recovery', Component: SubscriptionRecoveryPage },
            ],
          },
          { path: 'notification-settings', Component: NotificationSettings },
          { path: 'settings', Component: SettingsPage },
          { path: 'users', Component: UsersPage },
        ],
      },
      { path: '*', Component: NotFoundPage },
    ],
  },
]);
