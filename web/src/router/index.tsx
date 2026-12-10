import { type ComponentType, useLayoutEffect, useRef } from 'react';
import { createBrowserRouter, Navigate, Outlet, useLocation } from 'react-router';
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

// Keep route matching and session loaders available while the matched component downloads.
function routeComponent(load: () => Promise<{ default: ComponentType }>) {
  const resolve = async () => (await load()).default;
  return { Component: resolve };
}

const loadPublicStatus = () => import('@/views/public-status');
const loadPresetEditor = () => import('@/views/protocol-preset-new');
const loadOutboundEditor = () => import('@/views/outbound-configs/OutboundEditPage');
const loadTemplateEditor = () => import('@/views/subscriptions/TemplateWorkbenchPage');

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
      { path: '/', lazy: routeComponent(loadPublicStatus) },
      { path: '/status', element: <Navigate to="/" replace /> },
      { path: '/status/:nodeId', lazy: routeComponent(loadPublicStatus) },
      { path: '/member', lazy: routeComponent(() => import('@/views/member')) },
      { path: '/login', loader: loginLoader, lazy: routeComponent(() => import('@/views/login')) },
      {
        path: '/accept-invitation',
        lazy: routeComponent(() => import('@/views/accept-invitation')),
      },
      {
        loader: requireSession,
        shouldRevalidate: revalidateSession,
        lazy: routeComponent(() => import('@/layouts/AuthenticatedLayout')),
        children: [
          { path: 'overview', lazy: routeComponent(() => import('@/views/home')) },
          { path: 'nodes', lazy: routeComponent(() => import('@/views/nodes')) },
          {
            path: 'nodes/public-status',
            lazy: routeComponent(() => import('@/views/status-page-settings')),
            handle: {
              headerBreadcrumb: true,
              hideMobileDock: true,
              backTo: '/nodes',
              backLabel: '节点',
            } satisfies PanelRouteHandle,
          },
          {
            path: 'nodes/:nodeId',
            lazy: routeComponent(() => import('@/views/node-details')),
            handle: {
              headerBreadcrumb: true,
              backTo: '/nodes',
              backLabel: '节点',
            } satisfies PanelRouteHandle,
          },
          {
            path: 'proxy',
            lazy: routeComponent(() => import('@/layouts/ProxyLayout')),
            children: [
              { index: true, element: <Navigate to="services" replace /> },
              { path: 'services', lazy: routeComponent(() => import('@/views/proxy-services')) },
              { path: 'relays', lazy: routeComponent(() => import('@/views/relay-routes')) },
              {
                path: 'protocol-presets',
                lazy: routeComponent(() => import('@/views/protocol-presets')),
              },
              { path: 'certificates', lazy: routeComponent(() => import('@/views/certificates')) },
              {
                path: 'protocol-presets/new',
                lazy: routeComponent(loadPresetEditor),
                handle: presetEditor,
              },
              {
                path: 'protocol-presets/:presetId/edit',
                lazy: routeComponent(loadPresetEditor),
                handle: presetEditor,
              },
              { path: 'outbounds', lazy: routeComponent(() => import('@/views/outbound-configs')) },
              {
                path: 'outbounds/new',
                lazy: routeComponent(loadOutboundEditor),
                handle: outboundEditor,
              },
              {
                path: 'outbounds/:outboundId/edit',
                lazy: routeComponent(loadOutboundEditor),
                handle: outboundEditor,
              },
            ],
          },
          {
            path: 'operations',
            lazy: {
              async Component() {
                const { default: SectionLayout } = await import('@/layouts/SectionLayout');
                return function OperationsLayout() {
                  return <SectionLayout section="operations" />;
                };
              },
            },
            children: [
              { index: true, element: <Navigate to="tasks" replace /> },
              { path: 'tasks', lazy: routeComponent(() => import('@/views/tasks')) },
              { path: 'audit-logs', lazy: routeComponent(() => import('@/views/audit-logs')) },
            ],
          },
          {
            path: 'subscriptions',
            lazy: routeComponent(() => import('@/views/subscriptions')),
            children: [
              {
                index: true,
                lazy: routeComponent(() => import('@/views/subscriptions/MembersWorkbenchPage')),
              },
              {
                path: 'members/:memberId',
                lazy: routeComponent(() => import('@/views/subscriptions/MemberDetailPage')),
                handle: {
                  headerBreadcrumb: true,
                  backTo: '/subscriptions',
                  backLabel: '订阅用户',
                } satisfies PanelRouteHandle,
              },
              {
                path: 'rules',
                lazy: routeComponent(() => import('@/views/subscriptions/SubscriptionRulesPage')),
              },
              {
                path: 'templates',
                lazy: routeComponent(
                  () => import('@/views/subscriptions/SubscriptionTemplatesPage'),
                ),
              },
              {
                path: 'templates/new',
                lazy: routeComponent(loadTemplateEditor),
                handle: templateEditor,
              },
              {
                path: 'templates/:templateId/edit',
                lazy: routeComponent(loadTemplateEditor),
                handle: templateEditor,
              },
              {
                path: 'recovery',
                lazy: routeComponent(
                  () => import('@/views/subscriptions/SubscriptionRecoveryPage'),
                ),
              },
            ],
          },
          {
            path: 'notification-settings',
            lazy: routeComponent(() => import('@/views/notification-settings')),
          },
          { path: 'settings', lazy: routeComponent(() => import('@/views/settings')) },
          { path: 'users', lazy: routeComponent(() => import('@/views/users')) },
        ],
      },
      { path: '*', lazy: routeComponent(() => import('@/views/not-found')) },
    ],
  },
]);
