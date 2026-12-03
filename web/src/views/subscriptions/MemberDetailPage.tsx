import { useCallback, useEffect, useRef, useState } from 'react';
import { useLocation, useNavigate, useParams, useSearchParams } from 'react-router';
import { ApiError } from '@/api/client';
import { getMember, type MemberDetail } from '@/api/members';
import { Button } from '@/components/arc/button/button';
import { Tabs, TabsContent, TabsTrigger } from '@/components/arc/tabs/tabs';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import EmptyStates from '@/components/empty-states';
import InitialSkeleton from '@/components/initial-skeleton';
import { PageTabsList } from '@/components/page-tabs';
import { Teleport } from '@/components/teleport';
import { useServerEvent } from '@/hooks/realtime';
import { useMemberTags } from '@/hooks/use-member-tags';
import MemberSwitcher from './components/MemberSwitcher';
import MemberWorkspace, { type MemberWorkspaceTab } from './components/MemberWorkspace';
import { useSubscriptionsContext } from './context';

const VALID_TABS: MemberWorkspaceTab[] = ['grants', 'quota', 'security', 'access'];

export default function MemberDetailPage() {
  const { memberId = '' } = useParams();
  const { state } = useLocation();
  const navigate = useNavigate();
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
  const [reloadTick, setReloadTick] = useState(0);
  const abortRef = useRef<AbortController | null>(null);

  const tagCatalog = useMemberTags(isAdmin);
  const allTags = tagCatalog.tags ?? [];

  const requestedTab = searchParams.get('tab') as MemberWorkspaceTab | null;
  const tab: MemberWorkspaceTab =
    requestedTab && VALID_TABS.includes(requestedTab) ? requestedTab : 'grants';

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
    void setSearchParams(params, { replace: true, preventScrollReset: true });
  }

  const loadMember = useCallback(
    async (id: string) => {
      if (!isAdmin || !id) {
        setMember(null);
        setLoading(false);
        return;
      }
      abortRef.current?.abort();
      const controller = new AbortController();
      abortRef.current = controller;
      setLoading(true);
      setMissing(false);
      try {
        const result = await getMember(id, controller.signal);
        if (!controller.signal.aborted) {
          setMember(result);
          setMissing(false);
        }
      } catch (error) {
        if (!controller.signal.aborted) {
          if (error instanceof ApiError && error.status === 404) {
            setMember(null);
            setMissing(true);
          } else {
            toast({
              id: `member-detail-${id}`,
              type: 'error',
              title: '未能读取订阅用户配置',
              description: error instanceof Error ? error.message : '请刷新重试。',
              action: { label: '重试', onClick: () => setReloadTick((v) => v + 1) },
            });
          }
        }
      } finally {
        if (!controller.signal.aborted) setLoading(false);
      }
    },
    [isAdmin, toast],
  );

  useEffect(() => {
    if (initialMember && initialMember.id === memberId) {
      setMember(initialMember);
    }
    void reloadTick;
    void loadMember(memberId);
    return () => abortRef.current?.abort();
  }, [initialMember, loadMember, memberId, reloadTick]);

  useServerEvent(
    (event) => {
      if (!isAdmin || !memberId) return;
      if (
        event.type === 'ready' ||
        (event.type === 'change' && ['engines', 'tasks', 'recovery'].includes(event.change.kind))
      ) {
        setReloadTick((v) => v + 1);
      }
    },
    isAdmin
      ? [
          { kind: 'engines', all: true },
          { kind: 'tasks', all: true },
          { kind: 'recovery', all: true },
        ]
      : [],
  );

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
              <Button variant="secondary" onClick={() => void navigate('/subscriptions')}>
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
              <Button variant="secondary" onClick={() => setReloadTick((v) => v + 1)}>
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
                  onUpdated={(next) => setMember(next)}
                  onReloadList={() => {
                    setReloadTick((v) => v + 1);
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
