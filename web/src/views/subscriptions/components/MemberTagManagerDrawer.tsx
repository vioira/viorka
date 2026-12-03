import { Check, Pencil, Plus, Tag, Trash2, X } from 'lucide-react';
import { type FormEvent, useState } from 'react';
import type { Session } from '@/api/auth';
import {
  createMemberTag,
  deleteMemberTag,
  type MemberTag,
  type MemberTagTone,
  updateMemberTag,
} from '@/api/members';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { Drawer, DrawerContent, DrawerTrigger } from '@/components/arc/drawer/drawer';
import { Input } from '@/components/arc/input/input';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { MEMBER_TAG_TONES, memberTagPillClass } from './member-tag-meta';

interface Props {
  session: Session;
  tags: MemberTag[];
  loading: boolean;
  onChanged: () => void;
  onFilterByTag: (tagId: string) => void;
}

export default function MemberTagManagerDrawer({
  session,
  tags,
  loading,
  onChanged,
  onFilterByTag,
}: Props) {
  const { toast } = useToastStack();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [name, setName] = useState('');
  const [tone, setTone] = useState<MemberTagTone>('neutral');
  const [editingId, setEditingId] = useState<string | null>(null);
  const [editName, setEditName] = useState('');
  const [editTone, setEditTone] = useState<MemberTagTone>('neutral');
  const [deleting, setDeleting] = useState<MemberTag | null>(null);

  async function handleCreate(event: FormEvent) {
    event.preventDefault();
    const trimmed = name.trim();
    if (!trimmed || busy) return;
    setBusy(true);
    try {
      const created = await createMemberTag(session, { name: trimmed, tone });
      setName('');
      setTone('neutral');
      onChanged();
      toast({
        id: `member-tag-created-${created.id}`,
        type: 'success',
        title: `已创建标签「${created.name}」`,
      });
    } catch (error) {
      toast({
        id: 'member-tag-create-error',
        type: 'error',
        title: '未能创建标签',
        description: error instanceof Error ? error.message : '标签名可能重复或已达上限。',
      });
    } finally {
      setBusy(false);
    }
  }

  function startEdit(tag: MemberTag) {
    setEditingId(tag.id);
    setEditName(tag.name);
    setEditTone(tag.tone);
  }

  async function saveEdit(tagId: string) {
    const trimmed = editName.trim();
    if (!trimmed || busy) return;
    setBusy(true);
    try {
      await updateMemberTag(session, tagId, { name: trimmed, tone: editTone });
      setEditingId(null);
      onChanged();
      toast({
        id: `member-tag-updated-${tagId}`,
        type: 'success',
        title: `已更新标签「${trimmed}」`,
      });
    } catch (error) {
      toast({
        id: `member-tag-update-err-${tagId}`,
        type: 'error',
        title: '未能更新标签',
        description: error instanceof Error ? error.message : '请检查标签名称后重试。',
      });
    } finally {
      setBusy(false);
    }
  }

  async function confirmDelete() {
    if (!deleting || busy) return;
    setBusy(true);
    try {
      await deleteMemberTag(session, deleting.id);
      const removed = deleting;
      setDeleting(null);
      onChanged();
      toast({
        id: `member-tag-deleted-${removed.id}`,
        type: 'info',
        title: `已删除标签「${removed.name}」`,
      });
    } catch (error) {
      toast({
        id: 'member-tag-delete-err',
        type: 'error',
        title: '未能删除标签',
        description: error instanceof Error ? error.message : '请刷新后重试。',
      });
    } finally {
      setBusy(false);
    }
  }

  return (
    <>
      <Drawer
        open={open}
        onOpenChange={(next) => {
          if (!busy) {
            setOpen(next);
            if (!next) setEditingId(null);
          }
        }}
      >
        <DrawerTrigger asChild>
          <Button type="button" variant="secondary">
            <Tag size={15} strokeWidth={1.75} aria-hidden="true" />
            <span>管理标签</span>
            <span className="tabular-nums text-text-secondary">{tags.length}</span>
          </Button>
        </DrawerTrigger>
        <DrawerContent
          side="right"
          className="w-[min(460px,100vw)]!"
          title="管理用户标签"
          description="用于分组筛选订阅用户，点击关联人数可直接筛选。"
          footer={
            <div className="flex w-full justify-end">
              <Button
                type="button"
                variant="secondary"
                disabled={busy}
                onClick={() => setOpen(false)}
              >
                完成
              </Button>
            </div>
          }
        >
          <div className="space-y-5">
            <form
              onSubmit={(event) => void handleCreate(event)}
              className="space-y-3 rounded-(--radius-control) border-[1px] border-border bg-surface-muted/40 p-4"
            >
              <h3 className="text-(length:--text-xs) font-medium text-foreground">新建标签</h3>
              <div className="flex items-end gap-2">
                <div className="min-w-0 flex-1">
                  <Input
                    label="标签名称"
                    hideLabel
                    placeholder="输入标签名称，如 VIP、年付"
                    maxLength={32}
                    disabled={busy}
                    value={name}
                    onChange={(event) => setName(event.target.value)}
                  />
                </div>
                <Button type="submit" loading={busy} disabled={busy || !name.trim()}>
                  <Plus size={15} strokeWidth={1.75} aria-hidden="true" />
                  添加
                </Button>
              </div>
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="mr-1 text-(length:--text-xs) text-text-secondary">语义色</span>
                {MEMBER_TAG_TONES.map((opt) => {
                  const selected = tone === opt.value;
                  return (
                    <button
                      key={opt.value}
                      type="button"
                      aria-pressed={selected}
                      disabled={busy}
                      onClick={() => setTone(opt.value)}
                      className={`inline-flex items-center rounded-full border-[1px] px-2.5 py-0.5 text-(length:--text-xs) transition-colors ${memberTagPillClass(opt.value, selected)}`}
                    >
                      {opt.label}
                    </button>
                  );
                })}
              </div>
            </form>

            <div className="space-y-2">
              <div className="flex items-center justify-between text-(length:--text-xs) text-text-secondary">
                <span className="tabular-nums">已有标签（{tags.length}）</span>
                <span>点击人数即可筛选</span>
              </div>

              {tags.length === 0 ? (
                <div className="rounded-(--radius-control) border-[1px] border-dashed border-border py-8 text-center text-(length:--text-xs) text-text-secondary">
                  {loading ? '正在读取标签列表' : '尚未创建用户标签'}
                </div>
              ) : (
                <ul className="divide-y divide-border-subtle overflow-hidden rounded-(--radius-control) border-[1px] border-border bg-surface">
                  {tags.map((tag) => {
                    const isEditing = editingId === tag.id;
                    return (
                      <li key={tag.id} className="px-3.5 py-2.5">
                        {isEditing ? (
                          <div className="space-y-2.5">
                            <div className="flex items-center gap-2">
                              <div className="min-w-0 flex-1">
                                <Input
                                  label="编辑标签名称"
                                  hideLabel
                                  maxLength={32}
                                  disabled={busy}
                                  value={editName}
                                  onChange={(event) => setEditName(event.target.value)}
                                />
                              </div>
                              <Button
                                type="button"
                                size="sm"
                                loading={busy}
                                disabled={busy || !editName.trim()}
                                aria-label="保存标签修改"
                                onClick={() => void saveEdit(tag.id)}
                              >
                                <Check size={14} strokeWidth={1.75} aria-hidden="true" />
                              </Button>
                              <Button
                                type="button"
                                size="sm"
                                variant="ghost"
                                disabled={busy}
                                aria-label="取消编辑标签"
                                onClick={() => setEditingId(null)}
                              >
                                <X size={14} strokeWidth={1.75} aria-hidden="true" />
                              </Button>
                            </div>
                            <div className="flex flex-wrap items-center gap-1.5">
                              {MEMBER_TAG_TONES.map((opt) => (
                                <button
                                  key={opt.value}
                                  type="button"
                                  aria-pressed={editTone === opt.value}
                                  disabled={busy}
                                  onClick={() => setEditTone(opt.value)}
                                  className={`inline-flex items-center rounded-full border-[1px] px-2.5 py-0.5 text-(length:--text-xs) transition-colors ${memberTagPillClass(opt.value, editTone === opt.value)}`}
                                >
                                  {opt.label}
                                </button>
                              ))}
                            </div>
                          </div>
                        ) : (
                          <div className="flex items-center justify-between gap-2">
                            <span
                              className={`inline-flex max-w-[11rem] truncate rounded-full border-[1px] px-2.5 py-0.5 text-(length:--text-xs) font-medium ${memberTagPillClass(tag.tone)}`}
                            >
                              {tag.name}
                            </span>
                            <div className="flex shrink-0 items-center gap-1">
                              <Button
                                type="button"
                                size="sm"
                                variant="ghost"
                                onClick={() => {
                                  onFilterByTag(tag.id);
                                  setOpen(false);
                                }}
                              >
                                <span className="tabular-nums">{tag.member_count ?? 0} 位用户</span>
                              </Button>
                              <Button
                                type="button"
                                size="sm"
                                variant="ghost"
                                disabled={busy}
                                aria-label={`编辑标签 ${tag.name}`}
                                onClick={() => startEdit(tag)}
                              >
                                <Pencil size={13} strokeWidth={1.75} aria-hidden="true" />
                              </Button>
                              <Button
                                type="button"
                                size="sm"
                                variant="ghost"
                                disabled={busy}
                                aria-label={`删除标签 ${tag.name}`}
                                onClick={() => setDeleting(tag)}
                              >
                                <Trash2
                                  size={13}
                                  strokeWidth={1.75}
                                  className="text-danger"
                                  aria-hidden="true"
                                />
                              </Button>
                            </div>
                          </div>
                        )}
                      </li>
                    );
                  })}
                </ul>
              )}
            </div>
          </div>
        </DrawerContent>
      </Drawer>

      <Dialog
        open={deleting !== null}
        onOpenChange={(next) => {
          if (!next && !busy) setDeleting(null);
        }}
      >
        {deleting && (
          <DialogContent
            title={`删除标签「${deleting.name}」？`}
            description={`将从所有关联用户中移除此标签（当前关联 ${deleting.member_count ?? 0} 位用户），不影响用户的订阅与授权。`}
            footer={
              <>
                <Button
                  type="button"
                  variant="secondary"
                  disabled={busy}
                  onClick={() => setDeleting(null)}
                >
                  取消
                </Button>
                <Button
                  type="button"
                  variant="danger"
                  loading={busy}
                  onClick={() => void confirmDelete()}
                >
                  确认删除标签
                </Button>
              </>
            }
          />
        )}
      </Dialog>
    </>
  );
}
