import { create } from 'zustand';
import { drafts } from './drafts';
import { MAX_CELLS, cellKey, cells, single, type Cell, type Column, type Layout } from './split';
import { newTaskDraftKey, protectNewTaskDraft, sweepNewTaskDrafts, trackNewTaskDrafts } from './split-drafts';

const TAB = 'ccdr.split', LAST = 'ccdr.split.last';
const WRITE_DELAY = 120;
type StorageName = 'sessionStorage' | 'localStorage';
type Split = {
  layout: Layout | null;
  cols: number;
  act(f: (l: Layout) => Layout | 'full'): boolean;
  setCols(n: number): void;
  reset(id: string | null): void;
};

const record = (v: unknown): v is Record<string, unknown> => !!v && typeof v === 'object';
const fraction = (v: unknown): v is number => typeof v === 'number' && v >= 0 && v <= 1;
const isCell = (v: unknown): v is Cell => record(v) && typeof v.key === 'string' && v.key !== ''
  && (v.kind === 'new' || (v.kind === 'session' && typeof v.id === 'string' && v.id !== ''));
const isColumn = (v: unknown): v is Column => record(v) && fraction(v.split) && v.split > 0 && v.split < 1
  && Array.isArray(v.cells) && (v.cells.length === 1 || v.cells.length === 2) && v.cells.every(isCell);

function isLayout(v: unknown): v is Layout {
  if (!record(v) || !Array.isArray(v.cols) || !v.cols.length || !v.cols.every(isColumn)
      || !Array.isArray(v.widths) || v.widths.length !== v.cols.length || !v.widths.every(w => fraction(w) && w > 0)
      || Math.abs(v.widths.reduce((a: number, b: number) => a + b, 0) - 1) > 0.000001) return false;

  const entries = v.cols.flatMap((c: Column) => c.cells);
  const ids = entries.flatMap((c: Cell) => c.kind === 'session' ? [c.id] : []);
  if (entries.length > MAX_CELLS || !entries.some(c => c.key === v.focus)
      || new Set(entries.map(c => c.key)).size !== entries.length || new Set(ids).size !== ids.length) return false;

  const closed = v.closed;
  return closed === null || (record(closed) && isCell(closed.cell)
    && typeof closed.col === 'number' && Number.isInteger(closed.col) && closed.col >= 0 && closed.col < MAX_CELLS
    && (closed.row === 0 || closed.row === 1));
}

function read(storage: StorageName, key: string): Layout | null | undefined {
  try {
    const raw = window[storage].getItem(key);
    if (raw === null) return undefined;
    const value: unknown = JSON.parse(raw);
    return value === null || isLayout(value) ? value : undefined;
  } catch { return undefined; }
}

function write(storage: StorageName, key: string, value: Layout | null): void {
  try { window[storage].setItem(key, JSON.stringify(value)); } catch { /* Layout still works in memory. */ }
}

function inherit(layout: Layout): Layout {
  let { focus } = layout;
  const copyCell = (cell: Cell): Cell => {
    if (cell.kind !== 'new') return cell;
    const key = cellKey();
    const text = drafts.get(newTaskDraftKey(cell.key));
    if (text) drafts.set(newTaskDraftKey(key), text);
    return { ...cell, key };
  };
  const cols = layout.cols.map(col => ({
    ...col,
    cells: col.cells.map(cell => {
      const copy = copyCell(cell);
      if (cell.key === layout.focus) focus = copy.key;
      return copy;
    }),
  }));
  const closed = layout.closed && { ...layout.closed, cell: copyCell(layout.closed.cell) };
  drafts.flush();
  return { ...layout, cols, focus, closed };
}

function initial(): Layout | null {
  const own = read('sessionStorage', TAB);
  const last = read('localStorage', LAST);
  const layout = own === undefined ? last ? inherit(last) : null : own;
  trackNewTaskDrafts(layout);
  sweepNewTaskDrafts([layout, last]);
  if (own === undefined) write('sessionStorage', TAB, layout);
  return layout;
}

export const split = create<Split>((set, get) => ({
  layout: initial(),
  cols: 1,
  act: f => {
    const { layout, cols } = get();
    if (!layout) return false;
    const next = f(layout);
    if (next === 'full') return false;
    const protectedLayout = protectNewTaskDraft(layout, next, cols);
    if (protectedLayout !== layout) set({ layout: protectedLayout });
    return true;
  },
  setCols: cols => { if (cols !== get().cols) set({ cols }); },
  reset: id => set({ layout: id === null ? null : single(id) }),
}));

let writeTimer: number | undefined;
function flushLayout(): void {
  window.clearTimeout(writeTimer);
  writeTimer = undefined;
  window.removeEventListener('pagehide', flushLayout);
  const { layout } = split.getState();
  write('sessionStorage', TAB, layout);
  write('localStorage', LAST, layout);
}

split.subscribe((state, previous) => {
  if (state.layout === previous.layout || typeof window === 'undefined') return;
  trackNewTaskDrafts(state.layout);
  if (writeTimer === undefined) window.addEventListener('pagehide', flushLayout);
  else window.clearTimeout(writeTimer);
  writeTimer = window.setTimeout(flushLayout, WRITE_DELAY);
});

export function isSplit(l: Layout | null): boolean {
  return !!l && cells(l).length > 1;
}
