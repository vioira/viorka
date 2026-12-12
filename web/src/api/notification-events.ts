import { ApiError } from './client';
import { type Notification, notificationEventKinds } from './settings';

export interface NotificationDelta {
  items: Notification[];
  removed_ids: string[];
}

function invalidNotification(): never {
  throw new ApiError('通知响应无效，请刷新通知重试。', 'invalid-response');
}

export function parseNotificationEvent(data: unknown, snapshot: boolean): NotificationDelta {
  let value: unknown;
  try {
    value = typeof data === 'string' ? JSON.parse(data) : data;
  } catch {
    invalidNotification();
  }
  if (
    !value ||
    typeof value !== 'object' ||
    !('items' in value) ||
    !Array.isArray(value.items) ||
    value.items.length > 100 ||
    !value.items.every(
      (item: unknown) =>
        typeof item === 'object' &&
        item !== null &&
        'id' in item &&
        typeof item.id === 'string' &&
        'node_id' in item &&
        typeof item.node_id === 'string' &&
        (!('node_name' in item) || typeof item.node_name === 'string') &&
        'created_at' in item &&
        typeof item.created_at === 'string' &&
        'message' in item &&
        typeof item.message === 'string' &&
        (!('title' in item) || typeof item.title === 'string') &&
        (!('event_kind' in item) ||
          notificationEventKinds.some((kind) => kind === item.event_kind)) &&
        'read' in item &&
        typeof item.read === 'boolean',
    )
  ) {
    invalidNotification();
  }
  if (snapshot) return { items: value.items, removed_ids: [] };
  if (
    !('removed_ids' in value) ||
    !Array.isArray(value.removed_ids) ||
    !value.removed_ids.every((id: unknown) => typeof id === 'string')
  ) {
    invalidNotification();
  }
  return { items: value.items, removed_ids: value.removed_ids };
}

export function applyNotificationDelta(
  current: Notification[],
  delta: NotificationDelta,
): Notification[] {
  const items = new Map(current.map((item) => [item.id, item]));
  for (const id of delta.removed_ids) items.delete(id);
  for (const item of delta.items) items.set(item.id, item);
  return [...items.values()]
    .sort((a, b) => {
      if (a.created_at !== b.created_at) return a.created_at < b.created_at ? 1 : -1;
      return a.id === b.id ? 0 : a.id < b.id ? 1 : -1;
    })
    .slice(0, 100);
}
