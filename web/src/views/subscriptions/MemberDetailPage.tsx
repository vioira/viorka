import { useEffect, useRef, useState } from 'react';
import { useLocation, useParams, useSearchParams } from 'react-router';
import { ApiError } from '@/api/client';
import { getMember, type MemberDetail } from '@/api/members';
import { Button } from '@/components/arc/button/button';
import { Tabs, TabsContent, TabsTrigger } from '@/components/arc/tabs/tabs';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import EmptyStates from '@/components/empty-states';
import InitialSkeleton from '@/components/initial-skeleton';
import { PageTabsList } from '@/components/page-tabs';
import { Teleport } from '@/components/teleport';
import { type ServerEvent, useServerEvent } from '@/hooks/realtime';
import { useDocumentTitle } from '@/hooks/use-document-title';
import { useReturnToList } from '@/hooks/use-list-return';
import { useMemberTags } from '@/hooks/use-member-tags';
import MemberSwitcher from './components/MemberSwitcher';
import MemberWorkspace, { type MemberWorkspaceTab } from './components/MemberWorkspace';
import { useSubscriptionsContext } from './context';

// Scope the controller to this member and admin session. Invalidations during
// a read request one trailing snapshot while the first snapshot can still render.
export function memberDetailReads(
  id: string,
  apply: (member: MemberDetail) => void,
  fail: (error: unknown) => void,
) {
  const controller = new AbortController();
  let reading = false;
  let pending = false;
  let localVersion = 0;
  let timer: ReturnType<typeof setTimeout> | undefined;

  async function refresh() {
    clearTimeout(timer);
    timer = undefined;
    if (controller.signal.aborted) return;
    if (reading) {
      pending = true;
      return;
    }
    reading = true;
    try {
      do {
        pending = false;
        const version = localVersion;
        try {
          const next = await getMember(id, controller.signal);
          if (!controller.signal.aborted && version === localVersion) apply(next);
        } catch (error) {
          if (!controller.signal.aborted && version === localVersion) fail(error);
        }
      } while (pending && !controller.signal.aborted);
    } finally {
      reading = false;
    }
  }

  return {
    refresh,
    changed(event: ServerEvent) {
      if (controller.signal.aborted) return;
      // A new grant can belong to a node absent from the previous snapshot.
      if (
        event.type !== 'ready' &&
        (event.type !== 'change' || !['engines', 'tasks', 'recovery'].includes(event.change.kind))
      )
        return;
      if (reading) pending = true;
      else timer ??= setTimeout(() => void refresh(), 500);
    },
    appliedLocally() {
      localVersion++;
      if (reading) pending = true;
    },
    dispose() {
      clearTimeout(timer);
      controller.abort();
    },
  };
}

const VALID_TABS: MemberWorkspaceTab[] = ['grants', 'quota', 'security', 'access'];

export default function MemberDetailPage() {
  const { memberId = '' } = useParams();
  return <MemberPage key={memberId} memberId={memberId} />;
}

function MemberPage({ memberId }: { memberId: string }) {
  const { state } = useLocation();
  const returnToList = useReturnToList('/subscriptions');
  const [searchParams, setSearchParams] = useSearchParams();
  const { session, isAdmin, rules } = useSubscriptionsContext();
  const { toast } = useToastStack();

  const initialMember =
    (state as { initialMember?: MemberDetail } | null)?.initialMember?.id === memberId
      ? ((state as { initialMember?: MemberDetail }).initialMember ?? null)
      : null;

  const [member, setMember] = useState<MemberDetail | null>(initialMember);
  const [loading, setLoading] = useState(!initialMember);
  const [missing, setMissing] = useState(false);
  const reads = useRef<ReturnType<typeof memberDetailReads> | null>(null);

  const tagCatalog = useMemberTags(isAdmin);
  const allTags = tagCatalog.tags ?? [];

  const requestedTab = searchParams.get('tab') as MemberWorkspaceTab | null;
  const tab: MemberWorkspaceTab =
    requestedTab && VALID_TABS.includes(requestedTab) ? requestedTab : 'grants';

  useDocumentTitle(member ? [member.username, '订阅用户'] : ['订阅用户']);

  const selectedTabRef = useRef(tab);
  useEffect(() => {
    selectedTabRef.current = tab;
  }, [tab]);

  function selectTab(next: string) {
    if (!VALID_TABS.includes(next as MemberWorkspaceTab)) return;
    if (selectedTabRef.current === next) return;
    selectedTabRef.current = next as MemberWorkspaceTab;
    const params = new URLSearchParams(searchParams);
    params.set('tab', next);
    void setSearchParams(params, { replace: true, preventScrollReset: true, state });
  }

  useServerEvent(
    (event) => reads.current?.changed(event),
    isAdmin
      ? [
          { kind: 'engines', all: true },
          { kind: 'tasks', all: true },
          { kind: 'recovery', all: true },
        ]
      : [],
  );

  useEffect(() => {
    if (!isAdmin || !memberId) {
      setMember(null);
      setLoading(false);
      return;
    }
    const loader = memberDetailReads(
      memberId,
      (next) => {
        setMember(next);
        setMissing(false);
        setLoading(false);
      },
      (error) => {
        setLoading(false);
        if (error instanceof ApiError && error.status === 404) {
          setMember(null);
          setMissing(true);
          return;
        }
        toast({
          id: `member-detail-${memberId}`,
          type: 'error',
          title: '未能读取订阅用户配置',
          description: error instanceof Error ? error.message : '请刷新重试。',
          action: { label: '重试', onClick: () => void loader.refresh() },
        });
      },
    );
    reads.current = loader;
    setLoading(true);
    void loader.refresh();
    return () => {
      loader.dispose();
      reads.current = null;
    };
  }, [isAdmin, memberId, toast]);

  if (!isAdmin) {
    return (
      <EmptyStates
        variant="forbidden"
        title="需要管理员权限"
        description="仅管理员可管理订阅用户、个人订阅链接与服务授权。"
      />
    );
  }

  const grantCount =
    (member?.subscription?.services.length ?? 0) + (member?.relay_routes.length ?? 0);

  return (
    <div className="min-w-0">
      <Teleport to="#panel-header">
        <MemberSwitcher member={member} missing={missing} />
      </Teleport>

      {missing ? (
        <div className="v-card">
          <EmptyStates
            headingLevel={2}
            variant="not-found"
            title="未找到该订阅用户"
            description="该用户可能不存在或已被移除。"
            action={
              <Button variant="secondary" onClick={() => void returnToList()}>
                返回订阅用户列表
              </Button>
            }
          />
        </div>
      ) : !member && loading ? (
        <div className="v-card">
          <InitialSkeleton label="正在读取订阅用户配置" lines={6} />
        </div>
      ) : !member ? (
        <div className="v-card">
          <EmptyStates
            headingLevel={2}
            variant="unknown"
            title="订阅用户尚未读取"
            action={
              <Button variant="secondary" onClick={() => void reads.current?.refresh()}>
                重新加载
              </Button>
            }
          />
        </div>
      ) : (
        <Tabs value={tab} onValueChange={selectTab} className="min-w-0">
          <PageTabsList aria-label="订阅用户配置分区">
            <TabsTrigger value="grants">
              <span className="tabular-nums">授权服务与中转 ({grantCount})</span>
            </TabsTrigger>
            <TabsTrigger value="quota">双额度与账期</TabsTrigger>
            <TabsTrigger value="security">订阅链接与安全</TabsTrigger>
            <TabsTrigger value="access">拉取记录</TabsTrigger>
          </PageTabsList>

          {VALID_TABS.map((tabKey) => (
            <TabsContent
              key={tabKey}
              value={tabKey}
              forceMount
              hidden={tab !== tabKey}
              className="space-y-6"
            >
              {tab === tabKey && (
                <MemberWorkspace
                  key={member.id}
                  member={member}
                  tab={tab}
                  rules={rules}
                  session={session}
                  allTags={allTags}
                  onUpdated={(next) => {
                    reads.current?.appliedLocally();
                    setMember(next);
                  }}
                  onDeleted={() => void returnToList(true)}
                  onReloadList={() => {
                    void reads.current?.refresh();
                    void tagCatalog.refresh();
                  }}
                />
              )}
            </TabsContent>
          ))}
        </Tabs>
      )}
    </div>
  );
}
