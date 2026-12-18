import { Link } from 'react-router';
import type { PublishedNode } from '@/api/public-status';
import { useListItemState } from '@/hooks/use-list-return';

export function publicNodePath(id: string) {
  return `/status/${encodeURIComponent(id)}`;
}

export default function PublicNodeLink({
  node,
  className,
}: {
  node: PublishedNode;
  className: string;
}) {
  const origin = useListItemState();
  return (
    <Link className={className} to={publicNodePath(node.id)} state={origin}>
      {node.alias}
    </Link>
  );
}
