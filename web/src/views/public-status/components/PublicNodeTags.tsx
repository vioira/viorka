import { X } from 'lucide-react';
import { createContext, useContext, useLayoutEffect, useRef } from 'react';
import { Link } from 'react-router';
import { Badge, type BadgeColor } from '@/components/arc/badge/badge';

const tagColors: readonly BadgeColor[] = ['amber', 'teal', 'violet', 'rose', 'sky'];

// The detail snapshot only contains one node. Use the label so filtering and sorting keep its color.
export function publicTagColor(label: string) {
  let hash = 0;
  for (let i = 0; i < label.length; i++) hash = (hash * 33 + label.charCodeAt(i)) >>> 0;
  return tagColors[hash % tagColors.length];
}

export const PublicTagFilter = createContext<{
  selected: string | null;
  toggle: (label: string) => void;
} | null>(null);

const tagControl =
  'group/tag inline-flex min-w-0 max-w-full scroll-my-4 items-center rounded-(--tooltip-radius) text-left max-sm:min-h-10 pointer-coarse:min-h-10';

function TagBadge({ label, removable }: { label: string; removable?: boolean }) {
  return (
    <Badge
      color={publicTagColor(label)}
      className="max-w-full rounded-(--tooltip-radius)! px-2! font-normal! [--badge-tint:16%]! group-hover/tag:[--badge-tint:20%]!"
    >
      <span className="py-0.5 leading-(--leading-body) whitespace-normal wrap-anywhere underline-offset-2 group-aria-pressed/tag:underline">
        {label}
      </span>
      {removable && <X size={14} className="shrink-0" aria-hidden />}
    </Badge>
  );
}

export function ActiveTagFilter({ label, onClear }: { label: string; onClear: () => void }) {
  return (
    <button
      type="button"
      className={tagControl}
      aria-label={`清除标签筛选“${label}”`}
      onClick={onClear}
    >
      <TagBadge key={label} label={label} removable />
    </button>
  );
}

export default function PublicNodeTags({
  tags,
  listSearch,
}: {
  tags: string[];
  listSearch?: string;
}) {
  const filter = useContext(PublicTagFilter);
  const trigger = useRef<HTMLButtonElement>(null);
  useLayoutEffect(() => {
    // Filtering a long list can move the clicked card several screens away.
    if (!filter || !trigger.current) return;
    trigger.current.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    trigger.current = null;
  }, [filter]);

  return Array.from(new Set(tags.filter(Boolean))).map((label) => {
    const selected = filter?.selected === label;
    if (listSearch !== undefined) {
      const params = new URLSearchParams(listSearch);
      params.set('tag', label);
      return (
        <Link
          key={label}
          to={`/?${params}`}
          className={tagControl}
          aria-label={`查看标签“${label}”的节点`}
        >
          <TagBadge label={label} />
        </Link>
      );
    }
    if (!filter) return <TagBadge key={label} label={label} />;
    return (
      <button
        key={label}
        type="button"
        className={tagControl}
        aria-pressed={selected}
        aria-label={`按标签“${label}”筛选`}
        title={selected ? `取消标签筛选“${label}”` : `按标签“${label}”筛选`}
        onClick={(event) => {
          trigger.current = event.currentTarget;
          filter.toggle(label);
        }}
      >
        <TagBadge label={label} />
      </button>
    );
  });
}
