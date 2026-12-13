import { AlertCircle, ArrowRight } from 'lucide-react';
import { useState } from 'react';
import { Link, useNavigate } from 'react-router';
import type { OverviewAttention } from '@/api/overview';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Drawer, DrawerContent, useDrawerItem } from '@/components/arc/drawer/drawer';
import EmptyStates from '@/components/empty-states';
import InitialSkeleton from '@/components/initial-skeleton';
import { attentionCategoryLabel, formatCompactTime } from './overview-format';

const filterTabs = [
  { key: 'all', label: '全部' },
  { key: 'node', label: '节点' },
  { key: 'service', label: '服务与中转' },
  { key: 'lifecycle', label: '证书与续费' },
  { key: 'member', label: '成员' },
] as const;

type FilterKey = (typeof filterTabs)[number]['key'];

function resolveRoute(item: OverviewAttention): string {
  if (item.route) return item.route;
  if (item.node_id) return `/nodes/${encodeURIComponent(item.node_id)}`;
  return '/nodes';
}

type AttentionPanelProps = {
  preview: boolean;
  items: OverviewAttention[] | undefined;
  loaded: boolean;
  awaitingStats: boolean;
  isAdmin: boolean;
};

export function AttentionPanel({
  preview,
  items,
  loaded,
  awaitingStats,
  isAdmin,
}: AttentionPanelProps) {
  const navigate = useNavigate();
  const [filter, setFilter] = useState<FilterKey>('all');
  const [expanded, setExpanded] = useState(false);
  const [selected, setSelected] = useState<OverviewAttention | null>(null);
  if (preview && selected) setSelected(null);
  const drawerItem = useDrawerItem(selected);

  const list = items ?? [];
  const hasDanger = list.some((item) => item.tone === 'danger');
  const visibleTabs = isAdmin ? filterTabs : filterTabs.filter((tab) => tab.key !== 'member');
  const filtered =
    filter === 'all' ? list : list.filter((item) => (item.category ?? 'node') === filter);
  const visibleItems = expanded ? filtered : filtered.slice(0, 6);
  const remainingCount = Math.max(0, filtered.length - 6);

  return (
    <section aria-labelledby="attention-heading" className="v-card flex min-w-0 flex-col p-5">
      <div className="mb-3 flex items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-2">
          <h2 id="attention-heading" className="text-(length:--text-base) font-medium">
            需要关注
          </h2>
          {loaded && (
            <Badge
              tone={list.length === 0 ? 'success' : hasDanger ? 'danger' : 'warning'}
              size="sm"
              pill
              className="tabular-nums"
            >
              {list.length}
            </Badge>
          )}
        </div>
        {isAdmin && (
          <Link
            to="/notification-settings"
            className="inline-flex min-h-10 shrink-0 items-center text-(length:--text-xs) font-medium text-(--accent-strong) hover:underline sm:min-h-0"
          >
            告警规则
          </Link>
        )}
      </div>

      {!awaitingStats && loaded && list.length > 0 && (
        <div
          className="mb-3 flex items-center gap-1.5 overflow-x-auto pb-1"
          role="group"
          aria-label="关注项分类"
        >
          {visibleTabs.map((tab) => {
            const count =
              tab.key === 'all'
                ? list.length
                : list.filter((item) => (item.category ?? 'node') === tab.key).length;
            const active = filter === tab.key;
            return (
              <button
                key={tab.key}
                type="button"
                aria-pressed={active}
                onClick={() => setFilter(tab.key)}
                className={`cursor-pointer rounded-full border px-2.5 py-1 text-(length:--text-xs) font-medium whitespace-nowrap tabular-nums transition-colors ${
                  active
                    ? 'border-transparent bg-accent-subtle text-accent'
                    : 'border-border bg-transparent text-text-secondary hover:bg-surface-muted hover:text-foreground'
                }`}
              >
                {tab.label}
                {count > 0 ? ` ${count}` : ''}
              </button>
            );
          })}
        </div>
      )}

      {awaitingStats ? (
        <div className="min-h-56" aria-busy="true">
          <InitialSkeleton label="正在读取关注事项" />
        </div>
      ) : !filtered.length ? (
        <EmptyStates
          headingLevel={3}
          variant={loaded ? 'empty' : 'unknown'}
          title={
            !loaded
              ? '提醒尚未读取'
              : filter === 'all'
                ? '暂无需要关注的事项'
                : '当前分类暂无异常项'
          }
        />
      ) : (
        <>
          <ul className="space-y-2.5">
            {visibleItems.map((item) => {
              const stamp = formatCompactTime(item.occurred_at);
              const target = resolveRoute(item);
              return (
                <li
                  key={`${item.category ?? 'item'}-${item.node_id}-${item.title}`}
                  className="flex min-w-0 items-stretch gap-1 rounded-(--radius-control) border border-border-subtle bg-surface-muted transition-colors hover:border-border-strong"
                >
                  <button
                    type="button"
                    disabled={preview}
                    onClick={() => setSelected(item)}
                    className="flex min-w-0 flex-1 cursor-pointer items-start gap-2.5 rounded-l-(--radius-control) p-3 text-left transition-colors hover:bg-surface-raised/60"
                  >
                    <AlertCircle
                      size={16}
                      strokeWidth={1.75}
                      aria-hidden="true"
                      className={`mt-0.5 shrink-0 ${item.tone === 'danger' ? 'text-danger' : 'text-warning'}`}
                    />
                    <div className="min-w-0 flex-1 wrap-anywhere">
                      <div className="flex items-center justify-between gap-2">
                        <span className="truncate text-(length:--text-sm) font-medium">
                          {item.title}
                        </span>
                        {stamp ? (
                          <span className="shrink-0 text-(length:--text-xs) text-text-muted tabular-nums">
                            {stamp}
                          </span>
                        ) : null}
                      </div>
                      <p className="mt-1 text-(length:--text-xs) leading-relaxed text-text-secondary">
                        {item.detail}
                      </p>
                    </div>
                  </button>
                  {!preview && (
                    <Link
                      to={target}
                      aria-label={`前往处理 ${item.title}`}
                      className="inline-flex shrink-0 items-center gap-1 rounded-r-(--radius-control) border-l border-border-subtle px-2.5 text-(length:--text-xs) font-medium text-accent transition-colors hover:bg-surface-raised"
                    >
                      <span>前往</span>
                      <ArrowRight size={13} strokeWidth={1.75} aria-hidden="true" />
                    </Link>
                  )}
                </li>
              );
            })}
          </ul>
          {remainingCount > 0 && (
            <div className="mt-3 flex items-center justify-between gap-2 border-t border-border-subtle pt-2.5">
              <span className="text-(length:--text-xs) text-text-secondary tabular-nums">
                {expanded ? `已展示全部 ${filtered.length} 项` : `还有 ${remainingCount} 项待处理`}
              </span>
              <Button
                type="button"
                variant="ghost"
                size="sm"
                aria-expanded={expanded}
                onClick={() => setExpanded((prev) => !prev)}
              >
                {expanded ? '收起多余项' : `查看全部 (${filtered.length})`}
              </Button>
            </div>
          )}
        </>
      )}

      <Drawer open={selected !== null} onOpenChange={(open) => !open && setSelected(null)}>
        {drawerItem && (
          <DrawerContent
            title={drawerItem.title}
            titleDetail={attentionCategoryLabel(drawerItem.category)}
            footer={
              <div className="flex w-full items-center justify-end gap-3">
                <Button variant="secondary" type="button" onClick={() => setSelected(null)}>
                  关闭
                </Button>
                <Button
                  variant="primary"
                  type="button"
                  onClick={() => {
                    const target = resolveRoute(drawerItem);
                    setSelected(null);
                    void navigate(target);
                  }}
                >
                  前往处理
                </Button>
              </div>
            }
          >
            <div className="space-y-4">
              <div className="space-y-2 rounded-(--radius-control) border border-border-subtle bg-surface-muted p-4 text-(length:--text-sm)">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-text-secondary">分类</span>
                  <span className="font-medium">{attentionCategoryLabel(drawerItem.category)}</span>
                </div>
                <div className="flex items-center justify-between gap-2">
                  <span className="text-text-secondary">级别</span>
                  <Badge tone={drawerItem.tone === 'danger' ? 'danger' : 'warning'} size="sm">
                    {drawerItem.tone === 'danger' ? '严重' : '预警'}
                  </Badge>
                </div>
                {drawerItem.occurred_at ? (
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-text-secondary">记录时间</span>
                    <span className="tabular-nums">
                      {formatCompactTime(drawerItem.occurred_at)}
                    </span>
                  </div>
                ) : null}
              </div>
              <div className="space-y-1.5">
                <h3 className="text-(length:--text-xs) font-medium text-text-secondary">
                  异常详情
                </h3>
                <p className="text-(length:--text-sm) leading-relaxed">{drawerItem.detail}</p>
              </div>
            </div>
          </DrawerContent>
        )}
      </Drawer>
    </section>
  );
}
