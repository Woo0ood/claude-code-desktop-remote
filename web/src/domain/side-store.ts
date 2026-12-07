import { useEffect, useMemo } from 'react';
import { create } from 'zustand';
import { local } from './local';
import { forSession, valid, type Side } from './side';
import { cells, type Layout } from './split';
import { split } from './split-store';

const TAB = 'ccdr.pane', LAST = 'ccdr.pane.last';
const WRITE_DELAY = 120;
type StorageName = 'sessionStorage' | 'localStorage';
type Panes = Record<string, Side>;
type SideStore = {
  cells: Panes;
  overlay: Record<string, boolean>;
  revealDocked: Record<string, string>;
  act(key: string, session: string, f: (s: Side, overlay: boolean) => Side, showOverlay?: boolean): void;
  setOverlay(key: string, shown: boolean): void;
};

const isSingle = (key: string) => key.startsWith('single:');
const defaultOpen = () => local.get<unknown>('ccdr.panel', true) !== false;

function withoutOtherSingles<T>(records: Record<string, T>, key: string): Record<string, T> {
  if (!isSingle(key) || !Object.keys(records).some(k => k !== key && isSingle(k))) return records;
  return Object.fromEntries(Object.entries(records).filter(([k]) => k === key || !isSingle(k)));
}

function sessionCells(layout: Layout | null): Map<string, string> {
  const sessions = new Map<string, string>();
  if (layout) {
    for (const cell of cells(layout)) if (cell.kind === 'session') sessions.set(cell.key, cell.id);
  }
  return sessions;
}

function reconcile(records: Panes, active: Map<string, string>, layout: Layout | null): Panes {
  const remembered = layout?.closed?.cell;
  let next = records;
  for (const [key, pane] of Object.entries(records)) {
    if (isSingle(key)) continue;
    const session = active.get(key) ?? (remembered?.kind === 'session' && remembered.key === key ? remembered.id : undefined);
    if (session === pane.session) continue;
    if (next === records) next = { ...records };
    if (session === undefined) delete next[key];
    else next[key] = forSession(pane, session, pane.open);
  }
  return next;
}

function read(storage: StorageName, key: string): Panes | undefined {
  try {
    const value: unknown = JSON.parse(window[storage].getItem(key) ?? 'null');
    if (value === null || typeof value !== 'object' || Array.isArray(value)) return undefined;
    const records = Object.fromEntries(Object.entries(value).filter((entry): entry is [string, Side] =>
      valid(entry[1]) && (!isSingle(entry[0]) || entry[0] === 'single:' + entry[1].session)));
    const single = Object.keys(records).findLast(isSingle);
    return single === undefined ? records : withoutOtherSingles(records, single);
  } catch { return undefined; }
}

function write(storage: StorageName, key: string, value: Panes): void {
  try { window[storage].setItem(key, JSON.stringify(value)); } catch { /* Panes still work in memory. */ }
}

function initial(): Panes {
  const own = read('sessionStorage', TAB);
  const layout = split.getState().layout;
  const records = reconcile(own ?? read('localStorage', LAST) ?? {}, sessionCells(layout), layout);
  if (records !== own) write('sessionStorage', TAB, records);
  return records;
}

function withOverlay(overlay: SideStore['overlay'], key: string, shown: boolean): SideStore['overlay'] {
  if ((overlay[key] === true) === shown) return overlay;
  if (shown) return { ...overlay, [key]: true };
  const next = { ...overlay };
  delete next[key];
  return next;
}

export const side = create<SideStore>(set => ({
  cells: initial(),
  overlay: {},
  revealDocked: {},
  act: (key, session, f, showOverlay) => set(state => {
    if (!isSingle(key)) {
      const layout = split.getState().layout;
      const occupant = layout && cells(layout).find(cell => cell.key === key);
      if (occupant && (occupant.kind !== 'session' || occupant.id !== session)) return state;
    }
    const records = withoutOtherSingles(state.cells, key);
    const overlay = withoutOtherSingles(state.overlay, key);
    const previous = Object.hasOwn(records, key) ? records[key] : undefined;
    const current = forSession(previous, session, defaultOpen());
    const wasOverlay = overlay[key] === true;
    const next = f(current, wasOverlay);
    const dismiss = current.auto && current.tabs.length > 1 && next.tabs.length === 1;
    return {
      cells: next === previous ? records : { ...records, [key]: next },
      overlay: withOverlay(overlay, key, !dismiss && (showOverlay ?? wasOverlay)),
    };
  }),
  setOverlay: (key, shown) => set(state => {
    const cells = withoutOtherSingles(state.cells, key);
    return { cells, overlay: withOverlay(withoutOtherSingles(state.overlay, key), key, shown) };
  }),
}));

let writeTimer: number | undefined;
function flushPanes(): void {
  window.clearTimeout(writeTimer);
  writeTimer = undefined;
  window.removeEventListener('pagehide', flushPanes);
  const { cells } = side.getState();
  write('sessionStorage', TAB, cells);
  write('localStorage', LAST, cells);
}

side.subscribe((state, previous) => {
  if (state.cells === previous.cells || typeof window === 'undefined') return;
  if (writeTimer === undefined) window.addEventListener('pagehide', flushPanes);
  else window.clearTimeout(writeTimer);
  writeTimer = window.setTimeout(flushPanes, WRITE_DELAY);
});

split.subscribe((state, previous) => {
  if (state.layout === previous.layout) return;
  const active = sessionCells(state.layout);
  const before = sessionCells(previous.layout);
  const current = side.getState();
  const cells = reconcile(current.cells, active, state.layout);
  const visible = Object.entries(current.overlay).filter(([key]) =>
    isSingle(key) || (active.has(key) && active.get(key) === before.get(key)));
  const overlay = visible.length === Object.keys(current.overlay).length ? current.overlay : Object.fromEntries(visible);
  const pending = Object.entries(current.revealDocked).filter(([key, session]) => active.get(key) === session);
  const revealDocked = pending.length === Object.keys(current.revealDocked).length ? current.revealDocked : Object.fromEntries(pending);
  if (cells !== current.cells || overlay !== current.overlay || revealDocked !== current.revealDocked) {
    side.setState({ cells, overlay, revealDocked });
  }
});

export function useSide(key: string | null, session: string): Side {
  const stored = side(s => key !== null && Object.hasOwn(s.cells, key) ? s.cells[key] : undefined);
  useEffect(() => {
    if (key === null || !isSingle(key)) return;
    const current = side.getState();
    const cells = withoutOtherSingles(current.cells, key);
    const overlay = withoutOtherSingles(current.overlay, key);
    if (cells !== current.cells || overlay !== current.overlay) side.setState({ cells, overlay });
  }, [key]);
  return useMemo(() => forSession(stored, session, defaultOpen()), [key, stored, session]);
}
