import { apiRequest } from './client';
export type SearchItem = {
  kind:
    | 'node'
    | 'service'
    | 'relay'
    | 'member'
    | 'preset'
    | 'outbound'
    | 'certificate'
    | 'template'
    | 'rule';
  id: string;
  name: string;
  detail: string;
};
export const searchEntities = (q: string, signal: AbortSignal) =>
  apiRequest<{ items: SearchItem[] }>('/search', { query: { q }, signal });
