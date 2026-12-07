import { useMemo } from 'react';
import { keepPreviousData, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query';
import { call } from './http';
import { t } from '../i18n';
import { applySessions } from './sessions-cache';
import type { Live, SessionPage, SlimSession, StreamEvents } from './types';

const LIST = ['sessions'] as const, LIVE = ['live'] as const, FIRST = 100, STREAM_LIMIT = 80;
const allList = (archived: boolean) => [...LIST, 'all', archived] as const;
const page = (q: Record<string, string | number>, signal?: AbortSignal) => call<SessionPage>('/api/ext/sessions?' + new URLSearchParams(Object.entries(q).map(([k, v]) => [k, String(v)])).toString(), { signal });
/** A task has no name until Claude has thought of one. */
export const named = (s: SlimSession): SlimSession => (s.title === '(untitled)' ? { ...s, title: t('new.title') } : s);
const namedPage = (p: SessionPage): SessionPage => (p.sessions.some(s => named(s) !== s) ? { ...p, sessions: p.sessions.map(named) } : p);
const unique = (l: SlimSession[]) => { const seen = new Set<string>(); return l.filter(s => !seen.has(s.id) && !!seen.add(s.id)); };

/** Every session loaded so far. Reading it again refreshes the top and keeps what was paged in below. */
export function useSessions() {
  const q = useQueryClient();
  const query = useQuery({
    queryKey: LIST, refetchInterval: 60000, select: namedPage,
    queryFn: async ({ signal }) => {
      const p = await page({ limit: FIRST }, signal), old = q.getQueryData<SessionPage>(LIST);
      const deep = old && old.sessions.length > FIRST && p.nextOffset !== null;
      return deep ? { ...p, sessions: unique([...p.sessions, ...old.sessions]).slice(0, p.total), nextOffset: old.nextOffset } : p;
    },
  });
  const more = async () => {
    const now = q.getQueryData<SessionPage>(LIST); if (!now || now.nextOffset === null) return;
    const p = await page({ limit: FIRST, offset: now.nextOffset });
    q.setQueryData<SessionPage>(LIST, s => (s ? { ...s, sessions: unique([...s.sessions, ...p.sessions]), nextOffset: p.nextOffset, total: p.total } : s));
  };
  return { ...query, more };
}
export function useAllSessions(archived: boolean, enabled: boolean) {
  return useQuery({
    queryKey: allList(archived), enabled, select: namedPage, refetchInterval: 60000,
    queryFn: ({ signal }) => page({ all: 1, archived: archived ? 1 : 0 }, signal),
  });
}

export function useFound(filter: { q: string; folder: string; archived: boolean }, enabled: boolean) {
  const on = enabled && !!(filter.q || filter.folder || filter.archived);
  return useQuery({ queryKey: ['sessions', 'find', filter], enabled: on, placeholderData: keepPreviousData, select: namedPage, queryFn: ({ signal }) => page({ limit: 100, q: filter.q, folder: filter.folder, archived: filter.archived ? 1 : 0 }, signal) });
}
export const useFolders = (enabled: boolean) => useQuery({ queryKey: ['folders'], enabled, staleTime: 60000, queryFn: ({ signal }) => call<{ folders: { cwd: string; name: string; ambiguous?: boolean }[] }>('/api/folders', { signal }) });

const active = (l: SlimSession[] | undefined) => !!l?.some(s => s.running || s.awaiting);
/** What running and waiting sessions are doing. Asked for every 3 s while there are any and the page is in view. */
export function useLive() {
  const q = useQueryClient(), list = useSessions().data?.sessions, on = active(list);
  const r = useQuery({ queryKey: LIVE, enabled: on, refetchInterval: 3000, queryFn: ({ signal }) => call<Live>('/api/ext/live', { signal }) });
  return useMemo(() => ({ rows: (on && r.data?.rows) || {}, pcIdle: r.data?.pcIdle ?? false, refresh: () => q.invalidateQueries({ queryKey: LIVE }) }), [on, r.data, q]);
}

export function onSessions(q: QueryClient, e: StreamEvents['sessions']): void {
  const order = e.delta ? e.order : e.sessions?.map(s => s.id);
  const before = q.getQueryData<SessionPage>(LIST);
  const top = new Set(order);
  const leftPagedTop = before && order && before.sessions.slice(0, Math.min(order.length, STREAM_LIMIT)).some(s => !top.has(s.id));
  if (before) {
    q.setQueryData<SessionPage>(LIST, { ...before, sessions: applySessions(before.sessions, e) });
    // One that left the top was archived or pushed down; only the server knows which.
    if (leftPagedTop) void q.invalidateQueries({ queryKey: LIST, exact: true });
  }
  const complete = q.getQueryData<SessionPage>(allList(false));
  if (complete && order) {
    // A stream below the limit describes the entire active list.
    const truncated = order.length >= STREAM_LIMIT;
    const leftTop = complete.sessions.slice(0, STREAM_LIMIT).some(s => !top.has(s.id));
    const update = { delta: true, order, rows: e.delta ? e.rows : e.sessions };
    const merged = applySessions(complete.sessions, update);
    const sessions = truncated ? merged : merged.filter(s => top.has(s.id));
    q.setQueryData<SessionPage>(allList(false), { ...complete, total: sessions.length, sessions });
    if (truncated && leftTop) void q.invalidateQueries({ queryKey: allList(false), exact: true });
    if (leftTop) void q.invalidateQueries({ queryKey: allList(true), exact: true });
  } else if (leftPagedTop) {
    void q.invalidateQueries({ queryKey: allList(true), exact: true });
  }
  void q.invalidateQueries({ queryKey: LIVE });
}
export const refreshAll = (q: QueryClient): void => { void q.invalidateQueries(); };
/** Show a change the server has confirmed without waiting for the next update. */
export const patchSession = (q: QueryClient, id: string, p: Partial<SlimSession>): void => {
  const patch = (s: SessionPage | undefined) => s && { ...s, sessions: s.sessions.map(x => (x.id === id ? { ...x, ...p } : x)) };
  q.setQueryData<SessionPage>(LIST, patch);
  q.setQueriesData<SessionPage>({ queryKey: [...LIST, 'all'] }, patch);
  if (p.archived !== undefined) {
    // The local record may lag a confirmed Desktop action.
    void q.invalidateQueries({ queryKey: allList(true), exact: true, refetchType: 'none' });
  }
};
