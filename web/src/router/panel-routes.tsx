import type { ComponentType } from 'react';
import { Navigate, type RouteObject } from 'react-router';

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

// Navigation and speculative imports share work, including editor aliases.
// A failed speculative import must never poison the next real navigation.
export function routeComponent(load: () => Promise<{ default: ComponentType }>) {
  let pending: Promise<ComponentType> | undefined;
  const resolve = () =>
    (pending ??= load()
      .then((module) => module.default)
      .catch((error) => {
        pending = undefined;
        throw error;
      }));
  return { Component: resolve };
}

// React Router consumes each lazy object in place. Only share the resolver.
const loadPresetEditor = routeComponent(() => import('@/views/protocol-preset-new'));
const loadOutboundEditor = routeComponent(
  () => import('@/views/outbound-configs/OutboundEditPage'),
);
const loadTemplateEditor = routeComponent(
  () => import('@/views/subscriptions/TemplateWorkbenchPage'),
);

export const panelRoutes = [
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
        lazy: { ...loadPresetEditor },
        handle: presetEditor,
      },
      {
        path: 'protocol-presets/:presetId/edit',
        lazy: { ...loadPresetEditor },
        handle: presetEditor,
      },
      { path: 'outbounds', lazy: routeComponent(() => import('@/views/outbound-configs')) },
      {
        path: 'outbounds/new',
        lazy: { ...loadOutboundEditor },
        handle: outboundEditor,
      },
      {
        path: 'outbounds/:outboundId/edit',
        lazy: { ...loadOutboundEditor },
        handle: outboundEditor,
      },
    ],
  },
  {
    path: 'operations',
    lazy: routeComponent(async () => {
      const { default: SectionLayout } = await import('@/layouts/SectionLayout');
      return { default: () => <SectionLayout section="operations" /> };
    }),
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
        lazy: routeComponent(() => import('@/views/subscriptions/SubscriptionTemplatesPage')),
      },
      {
        path: 'templates/new',
        lazy: { ...loadTemplateEditor },
        handle: templateEditor,
      },
      {
        path: 'templates/:templateId/edit',
        lazy: { ...loadTemplateEditor },
        handle: templateEditor,
      },
      {
        path: 'recovery',
        lazy: routeComponent(() => import('@/views/subscriptions/SubscriptionRecoveryPage')),
      },
    ],
  },
  {
    path: 'notification-settings',
    lazy: routeComponent(() => import('@/views/notification-settings')),
  },
  { path: 'settings', lazy: routeComponent(() => import('@/views/settings')) },
  { path: 'users', lazy: routeComponent(() => import('@/views/users')) },
] satisfies RouteObject[];
