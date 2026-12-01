import { createBrowserRouter, Navigate, useLocation } from 'react-router';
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
import SubscriptionsLayout from '@/views/subscriptions';
import SubscriptionEditPage from '@/views/subscriptions/SubscriptionEditPage';
import SubscriptionRecoveryPage from '@/views/subscriptions/SubscriptionRecoveryPage';
import SubscriptionRulesPage from '@/views/subscriptions/SubscriptionRulesPage';
import SubscriptionsListPage from '@/views/subscriptions/SubscriptionsListPage';
import SubscriptionTemplatesPage from '@/views/subscriptions/SubscriptionTemplatesPage';
import TemplateWorkbenchPage from '@/views/subscriptions/TemplateWorkbenchPage';
import TasksPage from '@/views/tasks';
import TopologyPage from '@/views/topology';
import UsersPage from '@/views/users';
import { loginLoader, requireMember, requireSession, revalidateSession } from './auth-loaders';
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
const subscriptionEditor = editorHandle('/subscriptions', '订阅列表');
const templateEditor = editorHandle('/subscriptions/templates', '配置模板');

const legacyRoutes: Record<string, string> = {
  'proxy-services': '/proxy/services',
  'protocol-presets': '/proxy/protocol-presets',
  outbounds: '/proxy/outbounds',
  tasks: '/operations/tasks',
  'audit-logs': '/operations/audit-logs',
};

function LegacyRedirect() {
  const { pathname, search, hash } = useLocation();
  const [, root, ...rest] = pathname.split('/');
  const suffix = rest.length ? `/${rest.join('/')}` : '';
  return <Navigate to={`${legacyRoutes[root]}${suffix}${search}${hash}`} replace />;
}

export const router = createBrowserRouter([
  {
    ErrorBoundary: RouteError,
    HydrateFallback: RoutePending,
    children: [
      { path: '/status/:nodeId?', Component: PublicStatus },
      { path: '/member', loader: requireMember, Component: MemberPage },
      { path: '/login', loader: loginLoader, Component: LoginPage },
      { path: '/accept-invitation', Component: AcceptInvitationPage },
      {
        path: '/',
        loader: requireSession,
        shouldRevalidate: revalidateSession,
        Component: AuthenticatedLayout,
        children: [
          { index: true, Component: HomePage },
          { path: 'nodes', Component: NodesPage },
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
          ...Object.keys(legacyRoutes).map((path) => ({
            path: `${path}/*`,
            Component: LegacyRedirect,
          })),
          { path: 'topology', Component: TopologyPage },
          {
            path: 'subscriptions',
            Component: SubscriptionsLayout,
            children: [
              { index: true, Component: SubscriptionsListPage },
              {
                path: 'new',
                Component: SubscriptionEditPage,
                handle: subscriptionEditor,
              },
              {
                path: ':subscriptionId/edit',
                Component: SubscriptionEditPage,
                handle: subscriptionEditor,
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
