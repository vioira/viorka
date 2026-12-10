import { Outlet, useLocation, useNavigate, useOutletContext } from 'react-router';
import type { Session } from '@/api/auth';
import { Tabs, TabsContent, TabsTrigger } from '@/components/arc/tabs/tabs';
import { PageTabsList } from '@/components/page-tabs';

interface SectionTab {
  label: string;
  path: string;
  adminOnly?: boolean;
}

const sections: Record<'operations', { label: string; tabs: SectionTab[] }> = {
  operations: {
    label: '运维',
    tabs: [
      { label: '任务中心', path: '/operations/tasks' },
      { label: '审计日志', path: '/operations/audit-logs', adminOnly: true },
    ],
  },
};

export default function SectionLayout({ section }: { section: keyof typeof sections }) {
  const { pathname } = useLocation();
  const navigate = useNavigate();
  const context = useOutletContext<Session>();
  const isAdmin = context?.user?.role === 'admin';
  const { label, tabs } = sections[section];
  const visibleTabs = tabs.filter((tab) => !tab.adminOnly || isAdmin);
  const active =
    visibleTabs.find((tab) => pathname === tab.path || pathname.startsWith(`${tab.path}/`))?.path ??
    visibleTabs[0].path;

  return (
    <Tabs value={active} onValueChange={(path) => void navigate(path)} className="min-w-0">
      <PageTabsList aria-label={`${label}分类`}>
        {visibleTabs.map((tab) => (
          <TabsTrigger key={tab.path} value={tab.path}>
            {tab.label}
          </TabsTrigger>
        ))}
      </PageTabsList>
      {visibleTabs.map((tab) => (
        <TabsContent
          key={tab.path}
          value={tab.path}
          forceMount
          hidden={active !== tab.path}
          className="space-y-6"
        >
          {active === tab.path && <Outlet context={context} />}
        </TabsContent>
      ))}
    </Tabs>
  );
}
