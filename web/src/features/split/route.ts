import { useQueries } from '@tanstack/react-query';
import { useContext, useEffect, useMemo, useReducer, useRef } from 'react';
import { useLocation, useNavigate, useNavigationType, useParams } from 'react-router';
import { asFailure } from '../../api/errors';
import { call } from '../../api/http';
import { useSessions } from '../../api/sessions';
import type { Loaded } from '../../api/transcript';
import type { SessionDetail } from '../../api/types';
import { starting } from '../../domain/panel';
import { cells, place, prune, single, type Layout } from '../../domain/split';
import { openTab, type Tab } from '../../domain/side';
import { side } from '../../domain/side-store';
import { discardNew, protectNewTaskDraft } from '../../domain/split-drafts';
import { isSplit, split } from '../../domain/split-store';
import { CLIBackend } from '../../i18n';
import { useWide } from '../../ui/wide';
import { PANES } from '../panes';
import { acknowledgeStartedCell, wasStartedInCell } from './commands';

const CHECK_INTERVAL = 5 * 60_000;
type Presence = 'active' | 'archived' | 'missing';
type Evidence = { presence: Presence; at: number };
// A session first opened from the archive can stay. One archived later leaves the split.
type SavedLayout = Layout & { activeSessions?: string[] };

const isMissing = (error: unknown) => {
  const failure = asFailure(error);
  return failure.code === 'NO_SUCH_SESSION' || failure.detail === 'no such session';
};

async function checkPresence(id: string, signal: AbortSignal): Promise<Evidence> {
  try {
    const { meta } = await call<SessionDetail>(`/api/session/${encodeURIComponent(id)}?limit=1`, { signal });
    return { presence: meta.archived ? 'archived' : 'active', at: Date.now() };
  } catch (error) {
    if (isMissing(error)) return { presence: 'missing', at: Date.now() };
    throw error;
  }
}

function sessionIds(layout: Layout): string[] {
  const remembered = cells(layout);
  if (layout.closed) remembered.push(layout.closed.cell);
  return [...new Set(remembered.flatMap(cell => cell.kind === 'session' ? [cell.id] : []))];
}

function usePresence(layout: Layout | null, wide: boolean) {
  const { data: list, dataUpdatedAt } = useSessions();
  const listed = useMemo(() => new Map(list?.sessions.map(row => [row.id, row.archived])), [list]);
  const missing = useMemo(() => wide && list && layout
    ? sessionIds(layout).filter(id => !listed.has(id))
    : [], [layout, list, listed, wide]);
  const loneCell = isSplit(layout) ? undefined : layout?.cols[0]?.cells[0];
  const loneSession = loneCell?.kind === 'session' ? loneCell.id : undefined;
  const previousList = useRef(listed);
  const absentSince = useRef(new Map<string, number>());
  const [, redraw] = useReducer(n => n + 1, 0);
  const now = Date.now();
  const graceEnd = Math.min(...missing.map(id => starting.get(id) ?? 0).filter(end => end > now));

  useEffect(() => {
    for (const id of absentSince.current.keys()) if (!missing.includes(id)) absentSince.current.delete(id);
    for (const id of missing) {
      if (!absentSince.current.has(id)) {
        absentSince.current.set(id, previousList.current.has(id) ? dataUpdatedAt : 0);
      }
    }
    previousList.current = listed;
  }, [dataUpdatedAt, listed, missing]);

  useEffect(() => {
    if (!Number.isFinite(graceEnd)) return;
    const timer = setTimeout(redraw, Math.max(0, graceEnd - Date.now()));
    return () => clearTimeout(timer);
  }, [graceEnd]);

  // Disabled observers can reuse active transcript requests and receive later stream updates.
  const transcripts = useQueries({
    queries: missing.map(id => ({
      queryKey: ['session', id],
      enabled: false,
      select: (data: Loaded) => data.meta?.archived,
    })),
    combine: results => results.map(result => ({
      fetching: result.isFetching,
      evidence: result.isError && isMissing(result.error)
        ? { presence: 'missing' as const, at: result.errorUpdatedAt }
        : result.data === undefined ? undefined
          : { presence: result.data ? 'archived' as const : 'active' as const, at: result.dataUpdatedAt },
    })),
  });
  const cached = useMemo(() => missing.map((id, i) => {
    const evidence = transcripts[i]?.evidence;
    const since = absentSince.current.get(id) ?? (previousList.current.has(id) ? dataUpdatedAt : 0);
    // An active transcript older than the first omission cannot explain why the row left.
    return evidence && evidence.at >= since ? evidence : undefined;
  }), [dataUpdatedAt, missing, transcripts]);
  const checked = useQueries({
    queries: missing.map((id, i) => ({
      queryKey: ['split-session-presence', id],
      queryFn: ({ signal }: { signal: AbortSignal }) => {
        const known = cached[i];
        return known && Date.now() - known.at < CHECK_INTERVAL ? known : checkPresence(id, signal);
      },
      enabled: id !== loneSession && !transcripts[i]?.fetching && (starting.get(id) ?? 0) <= now,
      gcTime: 0,
      staleTime: CHECK_INTERVAL,
      refetchInterval: CHECK_INTERVAL,
      refetchOnWindowFocus: false,
      refetchOnReconnect: false,
      retry: false,
      retryOnMount: false,
    })),
    combine: results => results.map(result => result.data),
  });

  return useMemo(() => {
    const presence = new Map<string, Presence>();
    for (const [id, archived] of listed) presence.set(id, archived ? 'archived' : 'active');
    for (const [i, id] of missing.entries()) {
      if ((starting.get(id) ?? 0) > Date.now()) continue;
      const current = cached[i], probe = checked[i];
      const latest = current && (!probe || current.at > probe.at) ? current : probe;
      if (latest) presence.set(id, latest.presence);
    }
    return presence;
  }, [cached, checked, graceEnd, listed, missing]);
}

function pruneLayout(layout: SavedLayout, presence: Map<string, Presence>): SavedLayout | null {
  const knownActive = Array.isArray(layout.activeSessions) ? layout.activeSessions : [];
  const ids = sessionIds(layout);
  const gone = new Set(ids.filter(id => {
    if ((starting.get(id) ?? 0) > Date.now()) return false;
    const status = presence.get(id);
    return status === 'missing' || (status === 'archived' && knownActive.includes(id));
  }));
  const next = gone.size ? prune(layout, id => !gone.has(id)) : layout;
  if (!next) return null;

  const activeSessions = sessionIds(next).filter(id => knownActive.includes(id) || presence.get(id) === 'active');
  if (activeSessions.length === knownActive.length && activeSessions.every(id => knownActive.includes(id))) return next;
  return { ...next, activeSessions };
}

function legacyTab(pane: string | undefined, params: URLSearchParams, cli: boolean): Tab | null {
  const file = params.get('file');
  if (file) return params.get('sent') === '1' ? { kind: 'file', path: file, source: 'sent' }
    : { kind: 'file', path: file, source: 'work', artifact: params.get('artifact') === '1' ? true : undefined };
  if (pane === 'controls') return { kind: 'controls' };
  if (pane && PANES.some(candidate => candidate.id === pane && !(cli && candidate.desktop))) {
    return { kind: 'pane', id: pane, arg: pane === 'pr' ? params.get('pr') || undefined : undefined };
  }
  return null;
}

export function useSplitRoute(urlId: string | null): void {
  const wide = useWide(), cli = useContext(CLIBackend);
  const layout = split(s => s.layout), discard = discardNew(s => s.request);
  const { pane } = useParams();
  const presence = usePresence(layout, wide);
  const { key, pathname, search, hash, state } = useLocation();
  const navigate = useNavigate(), action = useNavigationType();
  const seen = useRef<string | null>(null);
  const pending = useRef<string[]>([]);
  const migrated = useRef<string | null>(null);

  useEffect(() => {
    if (!wide) {
      seen.current = null;
      pending.current = [];
      migrated.current = null;
      return;
    }

    const before = split.getState().layout;
    let next = before;
    if (key !== seen.current) {
      seen.current = key;
      const landing = action === 'REPLACE' && !hash && state === null ? pending.current.lastIndexOf(pathname + search) : -1;
      pending.current = landing < 0 ? [] : pending.current.slice(landing + 1);
      if (landing < 0 && urlId !== null) {
        next = before ? protectNewTaskDraft(before, place(before, urlId), split.getState().cols) : single(urlId);
      }
    }
    if (next) next = pruneLayout(next, presence);
    if (next !== before) split.setState({ layout: next });

    const current = next && cells(next).find(cell => cell.key === next.focus);
    const id = current?.kind === 'session' ? current.id : null;
    if (current?.kind === 'session' && id === urlId) acknowledgeStartedCell(current);
    const params = new URLSearchParams(search);
    const legacy = urlId === null ? null : legacyTab(pane, params, cli);
    // A full grid of new-task drafts can defer placement until the user answers.
    if (legacy && urlId !== id && discardNew.getState().request?.sessionId === urlId) return;
    const migrate = legacy !== null && current?.kind === 'session' && id === urlId;
    if (migrate && migrated.current !== key) {
      side.getState().act(current.key, current.id, state => openTab(state, legacy, Date.now()));
      side.setState(state => ({ revealDocked: { ...state.revealDocked, [current.key]: current.id } }));
      migrated.current = key;
    }
    const finishedNewTask = current?.kind === 'session' && wasStartedInCell(current);
    // The layout can return to this URL while an earlier replace is still in flight.
    if ((!migrate && id === urlId) || (urlId === null && !isSplit(next) && !finishedNewTask)) return;
    if (!next && !isSplit(before)) return;
    const path = id === null ? '/' : `/s/${encodeURIComponent(id)}`;
    const count = params.size;
    params.delete('file');
    params.delete('sent');
    params.delete('artifact');
    params.delete('pr');
    const query = params.size === count ? search : params.size ? '?' + params : '';
    const target = path + query;
    if (pending.current.at(-1) === target) return;
    pending.current.push(target);
    void navigate(target, { replace: true });
  }, [action, cli, discard, hash, key, layout, navigate, pane, pathname, presence, search, state, urlId, wide]);
}
