import { Check, ChevronDown } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { useLocation, useNavigate } from 'react-router';
import { getMember, listMembers, type MemberDetail, type MemberSummary } from '@/api/members';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/arc/popover/popover';
import { SearchField } from '@/components/arc/search-field/search-field';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import EmptyStates from '@/components/empty-states';
import InitialSkeleton from '@/components/initial-skeleton';
import { memberStatusBadge } from './member-tag-meta';

function CategoryDot({ category, disabled }: { category?: string; disabled?: boolean }) {
  const cls = disabled
    ? 'bg-danger'
    : category === 'healthy'
      ? 'bg-success'
      : category === 'attention'
        ? 'bg-warning'
        : category === 'quota'
          ? 'bg-danger'
          : 'bg-text-muted';
  return <span aria-hidden="true" className={`size-2 shrink-0 rounded-full ${cls}`} />;
}

export default function MemberSwitcher({
  member,
  missing,
}: {
  member: MemberDetail | null;
  missing: boolean;
}) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const [debounced, setDebounced] = useState('');
  const [revision, setRevision] = useState(0);
  const [members, setMembers] = useState<MemberSummary[] | null>(null);
  const [loading, setLoading] = useState(false);
  const [switchingId, setSwitchingId] = useState<string | null>(null);

  const switchingRef = useRef<AbortController | null>(null);
  const { toast } = useToastStack();
  const navigate = useNavigate();
  const { search } = useLocation();

  useEffect(() => () => switchingRef.current?.abort(), []);

  useEffect(() => {
    const trimmed = query.trim();
    if (trimmed === debounced) return;
    const timer = window.setTimeout(() => setDebounced(trimmed), 180);
    return () => window.clearTimeout(timer);
  }, [debounced, query]);

  useEffect(() => {
    if (!open) return;
    void revision;
    const controller = new AbortController();
    setLoading(true);
    listMembers(debounced, 'all', '', 50, controller.signal)
      .then((res) => {
        if (!controller.signal.aborted) setMembers(res.items);
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted) return;
        toast({
          id: 'member-switcher-list',
          type: 'error',
          title: '未能读取订阅用户列表',
          description: error instanceof Error ? error.message : '请重新读取列表。',
          action: {
            label: '重试',
            onClick: () => setRevision((v) => v + 1),
          },
        });
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [debounced, open, revision, toast]);

  async function switchToMember(id: string) {
    switchingRef.current?.abort();
    const controller = new AbortController();
    switchingRef.current = controller;
    setSwitchingId(id);
    try {
      const nextMember = await getMember(id, controller.signal);
      if (controller.signal.aborted) return;
      await navigate(`/subscriptions/members/${encodeURIComponent(id)}${search}`, {
        state: { initialMember: nextMember },
        preventScrollReset: true,
      });
      setOpen(false);
    } catch (error) {
      if (!controller.signal.aborted) {
        toast({
          id: 'member-switcher-select',
          type: 'error',
          title: '未能切换订阅用户',
          description: error instanceof Error ? error.message : '请重试。',
        });
      }
    } finally {
      if (switchingRef.current === controller) {
        switchingRef.current = null;
        setSwitchingId(null);
      }
    }
  }

  const label = member?.username || (missing ? '用户不可用' : '正在读取用户');

  return (
    <div className="min-w-0 max-w-full sm:max-w-88">
      <Popover
        open={open}
        onOpenChange={(next) => {
          setOpen(next);
          if (!next) {
            setQuery('');
            setDebounced('');
          }
        }}
      >
        <PopoverTrigger asChild>
          <Button
            variant="secondary"
            className="max-w-full max-lg:@container max-lg:w-full"
            aria-label={`切换订阅用户，当前 ${label}`}
          >
            <span className="flex w-[100cqw] min-w-0 items-center gap-2 lg:w-64">
              <CategoryDot category={member?.category} disabled={member?.disabled} />
              <span className="min-w-0 truncate font-medium" title={label}>
                {label}
              </span>
              {member?.email && (
                <span
                  className="hidden min-w-0 truncate text-(length:--text-xs) text-text-secondary sm:inline"
                  title={member.email}
                >
                  {member.email}
                </span>
              )}
              <ChevronDown size={16} className="ml-auto shrink-0" aria-hidden="true" />
            </span>
          </Button>
        </PopoverTrigger>
        <PopoverContent
          align="start"
          aria-label="切换订阅用户"
          className="w-[min(21rem,calc(100vw-2rem))]"
          style={{ padding: 10, borderRadius: 'calc(var(--radius-control) + 8px)' }}
        >
          <div className="space-y-2.5">
            <SearchField
              label="快速筛选用户"
              hideLabel
              placeholder="搜索用户名、邮箱或标签"
              value={query}
              onValueChange={setQuery}
            />
            <div className="max-h-72 overflow-y-auto" aria-busy={loading}>
              {members === null && loading ? (
                <InitialSkeleton label="正在读取订阅用户" lines={4} />
              ) : !members || members.length === 0 ? (
                <EmptyStates
                  headingLevel={3}
                  compact
                  variant={members === null ? 'unknown' : query.trim() ? 'no-results' : 'empty'}
                  title={
                    members === null
                      ? '用户列表尚未读取'
                      : query.trim()
                        ? '没有匹配的用户'
                        : '暂无可切换的订阅用户'
                  }
                />
              ) : (
                <ul className="space-y-1" aria-label="订阅用户列表">
                  {members.map((item) => {
                    const current = item.id === member?.id;
                    const badge = memberStatusBadge(item);
                    return (
                      <li key={item.id}>
                        <Button
                          variant="ghost"
                          className="w-full rounded-(--radius-control)"
                          style={{
                            minHeight: 52,
                            padding: '8px 10px',
                            ...(current ? { background: 'var(--accent-subtle)' } : {}),
                          }}
                          loading={switchingId === item.id}
                          disabled={switchingId !== null}
                          aria-current={current ? 'page' : undefined}
                          onClick={() => {
                            if (current) setOpen(false);
                            else void switchToMember(item.id);
                          }}
                        >
                          <span className="flex w-full min-w-0 items-center justify-between gap-2.5 text-left">
                            <span className="min-w-0 flex-1">
                              <span className="block truncate font-medium text-foreground">
                                {item.username}
                              </span>
                              <span className="block truncate text-(length:--text-xs) text-text-secondary">
                                {item.email || '未填写邮箱'}
                              </span>
                            </span>
                            <Badge size="sm" pill tone={badge.tone} className="shrink-0">
                              {badge.label}
                            </Badge>
                            <span className="flex size-4 shrink-0 items-center text-accent">
                              {current && <Check size={15} aria-hidden="true" />}
                            </span>
                          </span>
                        </Button>
                      </li>
                    );
                  })}
                </ul>
              )}
            </div>
          </div>
        </PopoverContent>
      </Popover>
    </div>
  );
}
