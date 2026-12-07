import { create } from 'zustand';
import { drafts, NEW_TASK_DRAFT_PREFIX } from './drafts';
import { cellKey, cells, open, place, type Cell, type Layout } from './split';

type NewCell = Extract<Cell, { kind: 'new' }>;
type DiscardRequest = { cell: NewCell; sessionId?: string };

export const newTaskDraftKey = (key: string): string => NEW_TASK_DRAFT_PREFIX + key;
export const discardNew = create<{ request: DiscardRequest | null }>(() => ({ request: null }));

export function protectNewTaskDraft(before: Layout, next: Layout, cols: number): Layout {
  if (before.cols === next.cols) return next;
  const replaced = cells(before).find(cell => cell.key === next.focus);
  const incoming = cells(next).find(cell => cell.key === next.focus);
  if (replaced?.kind !== 'new' || incoming?.kind !== 'session') return next;

  // Replace an empty form directly. Keep a populated draft by opening beside it (right, then
  // below) or replacing the first session cell in column order. Ask only when neither fits.
  if (!drafts.get(newTaskDraftKey(replaced.key))) {
    drafts.clear(newTaskDraftKey(replaced.key));
    return next;
  }
  const anchored = { ...before, focus: replaced.key };
  const opened = open(anchored, { ...incoming, key: cellKey() }, 'right', cols);
  if (opened !== 'full') return opened;
  const session = cells(before).find(cell => cell.kind === 'session');
  if (session) return place({ ...before, focus: session.key }, incoming.id);
  discardNew.setState({ request: { cell: replaced, sessionId: incoming.id } });
  return before;
}

function draftKeys(layout: Layout | null | undefined): string[] {
  if (!layout) return [];
  const remembered = cells(layout);
  if (layout.closed) remembered.push(layout.closed.cell);
  return remembered.flatMap(cell => cell.kind === 'new' ? [newTaskDraftKey(cell.key)] : []);
}

const draftLock = (key: string) => 'ccdr.draft.' + key;
const releaseLocks = new Map<string, () => void>();

export function trackNewTaskDrafts(layout: Layout | null): void {
  const locks = globalThis.navigator?.locks;
  if (!locks) return;
  const keep = new Set(draftKeys(layout));
  for (const [key, release] of releaseLocks) {
    if (keep.has(key)) continue;
    release();
    releaseLocks.delete(key);
  }
  for (const key of keep) {
    if (releaseLocks.has(key)) continue;
    const released = new Promise<void>(release => { releaseLocks.set(key, release); });
    void locks.request(draftLock(key), { mode: 'shared' }, () => released).catch(() => {});
  }
}

export function sweepNewTaskDrafts(layouts: readonly (Layout | null | undefined)[]): void {
  const locks = globalThis.navigator?.locks;
  // The tab and latest snapshots cannot describe older layouts that are still open in other tabs.
  if (!locks) return;
  const keep = new Set(layouts.flatMap(draftKeys));
  for (const key of drafts.keys(NEW_TASK_DRAFT_PREFIX)) {
    if (keep.has(key)) continue;
    void locks.request(draftLock(key), { ifAvailable: true }, lock => {
      if (lock) drafts.clear(key);
    }).catch(() => {});
  }
}
