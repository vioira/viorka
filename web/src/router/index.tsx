import { createBrowserRouter, Navigate, Outlet, useRouteLoaderData } from 'react-router';
import { recentVisitOwner } from '@/layouts/recent-visits';
import { PublicStatusLayout } from '@/views/public-status/overview-cache';
import { loginLoader, requireSession, revalidateSession } from './auth-loaders';
import { panelRoutes, routeComponent } from './panel-routes';
import { RouteError, RoutePending } from './RouteFeedback';
import { useRouteScroll } from './scroll';

export type { PanelRouteHandle } from './panel-routes';

const loadPublicStatus = () => import('@/views/public-status');

function RootLayout() {
  const session = useRouteLoaderData<typeof requireSession>('panel');
  useRouteScroll(router, session && recentVisitOwner(session));
  return <Outlet />;
}

export const router = createBrowserRouter([
  {
    Component: RootLayout,
    ErrorBoundary: RouteError,
    HydrateFallback: RoutePending,
    children: [
      {
        Component: PublicStatusLayout,
        children: [
          { path: '/', lazy: routeComponent(loadPublicStatus) },
          { path: '/status/:nodeId', lazy: routeComponent(loadPublicStatus) },
        ],
      },
      { path: '/status', element: <Navigate to="/" replace /> },
      { path: '/member', lazy: routeComponent(() => import('@/views/member')) },
      { path: '/login', loader: loginLoader, lazy: routeComponent(() => import('@/views/login')) },
      {
        path: '/accept-invitation',
        lazy: routeComponent(() => import('@/views/accept-invitation')),
      },
      {
        id: 'panel',
        loader: requireSession,
        shouldRevalidate: revalidateSession,
        lazy: routeComponent(() => import('@/layouts/AuthenticatedLayout')),
        children: panelRoutes,
      },
      { path: '*', lazy: routeComponent(() => import('@/views/not-found')) },
    ],
  },
]);
