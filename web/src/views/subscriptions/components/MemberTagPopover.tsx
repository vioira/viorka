import { Plus, Tag } from 'lucide-react';
import { type FormEvent, type ReactNode, useEffect, useState } from 'react';
import type { Session } from '@/api/auth';
import { createMemberTag, type MemberDetail, type MemberTag, setMemberTags } from '@/api/members';
import { Button } from '@/components/arc/button/button';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { Drawer, DrawerContent, DrawerTrigger } from '@/components/arc/drawer/drawer';
import { Input } from '@/components/arc/input/input';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/arc/popover/popover';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { useResponsiveOverlay } from '@/hooks/use-mobile-viewport';
import { memberTagPillClass } from './member-tag-meta';

interface Props {
  session: Session;
  memberId: string;
  memberName: string;
  memberTags: MemberTag[];
  allTags: MemberTag[];
  onUpdated: (detail: MemberDetail) => void;
  onCatalogChanged: () => void;
  trigger?: ReactNode;
  align?: 'start' | 'center' | 'end';
}

export default function MemberTagPopover({
  session,
  memberId,
  memberName,
  memberTags,
  allTags,
  onUpdated,
  onCatalogChanged,
  trigger,
  align = 'start',
}: Props) {
  const { open, useDrawer: drawer, onOpenChange } = useResponsiveOverlay();
  const button = trigger ?? (
    <button
      type="button"
      data-card-interactive="1"
      aria-label={`编辑 ${memberName} 的标签`}
      onClick={(event) => event.stopPropagation()}
      className="inline-flex min-h-10 items-center gap-1 sm:min-h-0 rounded-full border-[1px] border-dashed border-border px-2 py-0.5 text-(length:--text-xs) text-text-secondary transition-colors hover:border-border-strong hover:text-foreground"
    >
      <Plus size={11} strokeWidth={1.75} aria-hidden="true" />
      <span>{memberTags.length === 0 ? '添加标签' : '标签'}</span>
    </button>
  );
  const editor = open && (
    <MemberTagPopoverBody
      drawer={drawer}
      session={session}
      memberId={memberId}
      memberName={memberName}
      memberTags={memberTags}
      allTags={allTags}
      onUpdated={onUpdated}
      onCatalogChanged={onCatalogChanged}
    />
  );
  if (drawer) {
    return (
      <Drawer open={open} onOpenChange={onOpenChange}>
        <DrawerTrigger asChild>{button}</DrawerTrigger>
        <DrawerContent
          title="编辑标签"
          titleDetail={memberName}
          side="bottom"
          className="wrap-anywhere"
          onClick={(event) => event.stopPropagation()}
        >
          {editor}
        </DrawerContent>
      </Drawer>
    );
  }
  return (
    <Popover modal open={open} onOpenChange={onOpenChange}>
      <PopoverTrigger asChild>{button}</PopoverTrigger>
      <PopoverContent
        align={align}
        aria-label={`编辑 ${memberName} 的标签`}
        className="w-[min(20rem,calc(100vw-24px))] p-0!"
        onClick={(event) => event.stopPropagation()}
      >
        {editor}
      </PopoverContent>
    </Popover>
  );
}

function MemberTagPopoverBody({
  drawer,
  session,
  memberId,
  memberName,
  memberTags,
  allTags,
  onUpdated,
  onCatalogChanged,
}: Omit<Props, 'trigger' | 'align'> & { drawer: boolean }) {
  const { toast } = useToastStack();
  const [selectedIds, setSelectedIds] = useState<string[]>(() => memberTags.map((t) => t.id));
  const [busy, setBusy] = useState(false);
  const [newName, setNewName] = useState('');

  useEffect(() => {
    setSelectedIds(memberTags.map((t) => t.id));
  }, [memberTags]);

  async function toggleTag(tagId: string, checked: boolean) {
    if (busy) return;
    const next = checked
      ? selectedIds.includes(tagId)
        ? selectedIds
        : [...selectedIds, tagId]
      : selectedIds.filter((id) => id !== tagId);
    const previous = selectedIds;
    setSelectedIds(next);
    setBusy(true);
    try {
      const detail = await setMemberTags(session, memberId, next);
      onUpdated(detail);
      onCatalogChanged();
    } catch (error) {
      setSelectedIds(previous);
      toast({
        id: `member-tag-set-${memberId}`,
        type: 'error',
        title: '未能更新用户标签',
        description: error instanceof Error ? error.message : '请稍后重试。',
      });
    } finally {
      setBusy(false);
    }
  }

  async function handleQuickCreate(event: FormEvent) {
    event.preventDefault();
    const trimmed = newName.trim();
    if (!trimmed || busy) return;
    setBusy(true);
    try {
      const existing = allTags.find((t) => t.name.toLowerCase() === trimmed.toLowerCase());
      const targetTag =
        existing ?? (await createMemberTag(session, { name: trimmed, tone: 'neutral' }));
      const next = selectedIds.includes(targetTag.id)
        ? selectedIds
        : [...selectedIds, targetTag.id];
      const detail = await setMemberTags(session, memberId, next);
      setSelectedIds(next);
      setNewName('');
      onUpdated(detail);
      onCatalogChanged();
      toast({
        id: `member-tag-create-${targetTag.id}`,
        type: 'success',
        title: `已为 ${memberName} 添加标签「${targetTag.name}」`,
      });
    } catch (error) {
      toast({
        id: `member-tag-create-err-${memberId}`,
        type: 'error',
        title: '未能创建或添加标签',
        description: error instanceof Error ? error.message : '请核对标签名称后重试。',
      });
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className={drawer ? 'space-y-3' : 'space-y-3 p-3.5'} data-card-interactive="1">
      {!drawer && (
        <div className="flex items-center gap-1.5 text-(length:--text-xs) font-medium text-foreground">
          <Tag size={13} strokeWidth={1.75} className="text-text-secondary" aria-hidden="true" />
          <span className="truncate">编辑 {memberName} 的标签</span>
        </div>
      )}

      {allTags.length === 0 ? (
        <p className="py-2 text-(length:--text-xs) text-text-secondary">
          暂无已有标签，可在下方输入名称直接创建并绑定。
        </p>
      ) : (
        <ul className="max-h-48 space-y-1 overflow-y-auto">
          {allTags.map((tag) => {
            const checked = selectedIds.includes(tag.id);
            return (
              <li
                key={tag.id}
                className="flex items-center justify-between gap-2 rounded-(--radius-control) px-2 py-1.5 hover:bg-surface-muted/60"
              >
                <div className="flex min-w-0 flex-1 items-center gap-2">
                  <Checkbox
                    aria-label={tag.name}
                    checked={checked}
                    disabled={busy}
                    onCheckedChange={(v) => void toggleTag(tag.id, v === true)}
                  />
                  <span
                    className={`inline-flex max-w-full truncate rounded-full border-[1px] px-2 py-0.5 text-(length:--text-xs) ${memberTagPillClass(tag.tone)}`}
                  >
                    {tag.name}
                  </span>
                </div>
                {typeof tag.member_count === 'number' && (
                  <span className="shrink-0 text-(length:--text-xs) tabular-nums text-text-muted">
                    {tag.member_count}
                  </span>
                )}
              </li>
            );
          })}
        </ul>
      )}

      <form
        onSubmit={(event) => void handleQuickCreate(event)}
        className="flex items-center gap-1.5 border-t-[1px] border-border-subtle pt-2.5"
      >
        <div className="min-w-0 flex-1">
          <Input
            label="新标签名"
            hideLabel
            placeholder="新标签名"
            maxLength={32}
            disabled={busy}
            value={newName}
            onChange={(event) => setNewName(event.target.value)}
          />
        </div>
        <Button type="submit" size="sm" loading={busy} disabled={busy || !newName.trim()}>
          新建
        </Button>
      </form>
    </div>
  );
}
