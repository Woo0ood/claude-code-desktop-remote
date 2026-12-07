import { drafts } from '../../domain/drafts';
import { cellKey, cells, close, place, type Cell } from '../../domain/split';
import { discardNew, newTaskDraftKey } from '../../domain/split-drafts';
import { isSplit, split } from '../../domain/split-store';
import { t } from '../../i18n';
import { toast } from '../../ui/toast';
import { openSplit } from './actions';

export function openNew(current: string | null, where: 'right' | 'below'): void {
  openSplit(current, { key: cellKey(), kind: 'new' }, where, t('split.full'));
}

export function newRight(current: string | null = null): void { openNew(current, 'right'); }
export function newBelow(current: string | null = null): void { openNew(current, 'below'); }

const startedCells = new WeakSet<Cell>();

export const wasStartedInCell = (cell: Cell): boolean => startedCells.has(cell);
export const acknowledgeStartedCell = (cell: Cell): void => { startedCells.delete(cell); };

function closeNow(cell: Cell): void {
  const { layout, act } = split.getState();
  if (!layout || !cells(layout).includes(cell)) return;
  const next = close(layout, cell.key);
  if (next === layout) return;
  if (cell.kind === 'new') {
    drafts.clear(newTaskDraftKey(cell.key));
    // A reopened draft keeps its key but cannot receive a start result from the discarded form.
    act(() => ({ ...next, closed: { ...next.closed!, cell: { ...cell } } }));
  } else {
    act(() => next);
  }
}

export function closeCell(key: string): void {
  const { layout } = split.getState();
  if (!layout || layout.cols.length === 1 && layout.cols[0]?.cells.length === 1) return;
  const cell = cells(layout).find(c => c.key === key);
  if (!cell) return;
  if (cell.kind === 'new' && drafts.get(newTaskDraftKey(key))) discardNew.setState({ request: { cell } });
  else closeNow(cell);
}

export function resolveDiscardNew(accept: boolean): void {
  const { request } = discardNew.getState();
  discardNew.setState({ request: null });
  if (!accept || !request) return;
  const { cell, sessionId } = request;
  if (sessionId === undefined) return closeNow(cell);
  const { layout } = split.getState();
  if (!layout || !cells(layout).includes(cell)) return;
  const next = place({ ...layout, focus: cell.key }, sessionId);
  if (!cells(next).includes(cell)) drafts.clear(newTaskDraftKey(cell.key));
  split.setState({ layout: next });
}

export function startInCell(cell: Extract<Cell, { kind: 'new' }>, id: string): void {
  const { layout } = split.getState();
  if (!layout || !cells(layout).includes(cell)) {
    toast.show({ text: t('split.startedAfterDiscard') });
    return;
  }
  const next = place({ ...layout, focus: cell.key }, id);
  const started = cells(next).find(c => c.key === cell.key);
  if (started?.kind === 'session' && !isSplit(next)) startedCells.add(started);
  drafts.clear(newTaskDraftKey(cell.key));
  split.setState({ layout: layout.focus === cell.key ? next : { ...next, focus: layout.focus } });
}
