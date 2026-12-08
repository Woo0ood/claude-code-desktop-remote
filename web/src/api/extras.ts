import { useEffect } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { call } from './http';
import type { Extras } from './types';

export const extrasKey = (id: string) => ['extras', id] as const;
export const extrasQuery = (id: string) => ({
  queryKey: extrasKey(id),
  queryFn: ({ signal }: { signal: AbortSignal }) => call<Extras>('/api/ext/extras?id=' + encodeURIComponent(id), { signal }),
});

/** The task list, pull requests, suggested tasks and permission mode. Refresh on log and turn changes. */
export function useExtras(id: string, running: boolean, mark: string): Extras {
  const q = useQueryClient(), r = useQuery({ ...extrasQuery(id), refetchInterval: running ? 10000 : 60000 });
  useEffect(() => { if (!mark) return; const i = setTimeout(() => void q.invalidateQueries({ queryKey: extrasKey(id) }), 400); return () => clearTimeout(i); }, [mark, running, id, q]);
  return { ...r.data, plan: r.data?.plan ?? [], prs: r.data?.prs ?? [], chips: r.data?.chips ?? [], permissionMode: r.isPending ? undefined : r.data?.permissionMode ?? null };
}
export const imageUrl = (id: string, row: string, n: number) => `/api/ext/image?id=${encodeURIComponent(id)}&row=${encodeURIComponent(row)}&n=${n}`;
