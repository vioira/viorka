import { Check, Minus, Plus, Tag } from 'lucide-react';
import { useState } from 'react';
import type { Session } from '@/api/auth';
import { batchUpdateMemberTags, type MemberSummary, type MemberTag } from '@/api/members';
import { Button } from '@/components/arc/button/button';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/arc/popover/popover';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { memberTagPillClass } from './member-tag-meta';

interface Props {
  session: Session;
  selectedMembers: Pick<MemberSummary, 'id' | 'tags'>[];
  visibleCount: number;
  allTags: MemberTag[];
  onSelectAllVisible: () => void;
  onClearSelection: () => void;
  onExitBatchMode: () => void;
  onApplied: () => void;
}

export default function BatchMemberTagBar({
  session,
  selectedMembers,
  visibleCount,
  allTags,
  onSelectAllVisible,
  onClearSelection,
  onExitBatchMode,
  onApplied,
}: Props) {
  const { toast } = useToastStack();
  const [busy, setBusy] = useState(false);
  const [moreOpen, setMoreOpen] = useState(false);

  const count = selectedMembers.length;

  function tagTriState(tagId: string): 'all' | 'some' | 'none' {
    if (count === 0) return 'none';
    let matched = 0;
    for (const member of selectedMembers) {
      if ((member.tags ?? []).some((t) => t.id === tagId)) matched++;
    }
    if (matched === count) return 'all';
    if (matched > 0) return 'some';
    return 'none';
  }

  async function applyBatchTag(tag: MemberTag) {
    if (busy || count === 0) return;
    const state = tagTriState(tag.id);
    const removing = state === 'all';
    setBusy(true);
    try {
      const res = await batchUpdateMemberTags(session, {
        member_ids: selectedMembers.map((m) => m.id),
        ...(removing ? { remove_tag_ids: [tag.id] } : { add_tag_ids: [tag.id] }),
      });
      onApplied();
      toast({
        id: `batch-member-tag-${tag.id}`,
        type: 'success',
        title: removing
          ? `已为 ${res.updated_count} 位用户移除「${tag.name}」`
          : `已为 ${res.updated_count} 位用户添加「${tag.name}」`,
      });
    } catch (error) {
      toast({
        id: 'batch-member-tag-error',
        type: 'error',
        title: '批量更新标签失败',
        description: error instanceof Error ? error.message : '请刷新后重试。',
      });
    } finally {
      setBusy(false);
    }
  }

  const quickTags = allTags.slice(0, 5);
  const overflowTags = allTags.slice(5);

  return (
    <div
      role="region"
      aria-label="批量订阅用户标签操作"
      className="sticky max-lg:[@media(height<30rem)]:static bottom-[calc(var(--mobile-dock-offset,0px)+0.5rem)] z-20 flex flex-wrap items-center justify-between gap-3 rounded-(--radius-panel) border-[1px] border-(--table-row-selected-border) bg-(--table-row-selected) px-4 py-3 shadow-(--shadow-floating) sm:static sm:shadow-none"
    >
      <div className="flex flex-wrap items-center gap-2 text-(length:--text-sm)">
        <span className="font-medium tabular-nums text-foreground">已选择 {count} 位用户</span>
        {count < visibleCount && (
          <Button
            type="button"
            variant="ghost"
            size="sm"
            disabled={busy}
            onClick={onSelectAllVisible}
          >
            <span className="tabular-nums">全选当前页 ({visibleCount})</span>
          </Button>
        )}
        {count > 0 && (
          <Button
            type="button"
            variant="ghost"
            size="sm"
            disabled={busy}
            onClick={onClearSelection}
          >
            清空选择
          </Button>
        )}
      </div>

      <div className="flex flex-wrap items-center gap-2">
        {count > 0 ? (
          allTags.length === 0 ? (
            <span className="text-(length:--text-xs) text-text-secondary">
              请先在「管理标签」中创建标签
            </span>
          ) : (
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="mr-0.5 text-(length:--text-xs) text-text-secondary">批量打标</span>
              {quickTags.map((tag) => {
                const state = tagTriState(tag.id);
                return (
                  <button
                    key={tag.id}
                    type="button"
                    disabled={busy}
                    title={
                      state === 'all'
                        ? `点击为所选用户移除「${tag.name}」`
                        : `点击为所选用户添加「${tag.name}」`
                    }
                    onClick={() => void applyBatchTag(tag)}
                    className={`inline-flex items-center gap-1 rounded-full border-[1px] px-2.5 py-1 text-(length:--text-xs) transition-colors disabled:opacity-50 ${memberTagPillClass(tag.tone, state !== 'none')}`}
                  >
                    {state === 'all' ? (
                      <Check size={12} strokeWidth={2} aria-hidden="true" />
                    ) : state === 'some' ? (
                      <Minus size={12} strokeWidth={2} aria-hidden="true" />
                    ) : (
                      <Plus size={12} strokeWidth={2} aria-hidden="true" />
                    )}
                    <span>{tag.name}</span>
                  </button>
                );
              })}

              {overflowTags.length > 0 && (
                <Popover open={moreOpen} onOpenChange={setMoreOpen}>
                  <PopoverTrigger asChild>
                    <Button type="button" size="sm" variant="secondary" disabled={busy}>
                      <Tag size={13} strokeWidth={1.75} aria-hidden="true" />
                      <span className="tabular-nums">更多 ({overflowTags.length})</span>
                    </Button>
                  </PopoverTrigger>
                  <PopoverContent align="end" className="w-64 p-2.5!">
                    <div className="max-h-56 space-y-1 overflow-y-auto">
                      {overflowTags.map((tag) => {
                        const state = tagTriState(tag.id);
                        return (
                          <button
                            key={tag.id}
                            type="button"
                            disabled={busy}
                            onClick={() => void applyBatchTag(tag)}
                            className="flex w-full items-center justify-between gap-2 rounded-(--radius-control) px-2.5 py-1.5 text-left hover:bg-surface-muted/60"
                          >
                            <span
                              className={`inline-flex truncate rounded-full border-[1px] px-2 py-0.5 text-(length:--text-xs) ${memberTagPillClass(tag.tone, state !== 'none')}`}
                            >
                              {tag.name}
                            </span>
                            <span className="text-(length:--text-xs) text-text-secondary">
                              {state === 'all' ? '移除' : state === 'some' ? '补全' : '添加'}
                            </span>
                          </button>
                        );
                      })}
                    </div>
                  </PopoverContent>
                </Popover>
              )}
            </div>
          )
        ) : (
          <span className="text-(length:--text-xs) text-text-secondary">
            勾选用户卡片后可批量添加或移除标签
          </span>
        )}

        <Button
          type="button"
          size="sm"
          variant="secondary"
          disabled={busy}
          onClick={onExitBatchMode}
        >
          完成
        </Button>
      </div>
    </div>
  );
}
