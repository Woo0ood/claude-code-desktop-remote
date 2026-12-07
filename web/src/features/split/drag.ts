import type { DragEvent } from 'react';
import { create } from 'zustand';
import { cellKey, cells, drop, holding, MAX_CELLS, single, swap, zoneAt, type Layout, type Zone } from '../../domain/split';
import { split } from '../../domain/split-store';
import { actOnSplit, alignSingleSession } from './actions';

const SESSION = 'application/x-ccdr-session';
const CELL = 'application/x-ccdr-cell';
type DragType = typeof SESSION | typeof CELL;
export type SplitDrag = { type: DragType; value: string; key: string; effect: 'copy' | 'move' };

export const splitDrag = create<{ active: SplitDrag | null }>(() => ({ active: null }));
let capture: AbortController | undefined;

export function endSplitDrag() {
  capture?.abort();
  capture = undefined;
  splitDrag.setState({ active: null });
}

function start(e: DragEvent, type: DragType, value: string) {
  const effect = type === SESSION ? 'copy' : 'move';
  e.dataTransfer.setData(type, value);
  e.dataTransfer.effectAllowed = effect;
  capture?.abort();
  capture = new AbortController();
  const { signal } = capture;
  const options = { capture: true, signal };
  // Native drags suppress input events. The next input also recovers a drag whose source was removed.
  for (const event of ['dragend', 'pointermove', 'mousemove', 'pointerdown', 'keydown', 'pagehide']) {
    window.addEventListener(event, endSplitDrag, options);
  }
  window.addEventListener('drop', () => {
    // Let the target handle this drop before clearing its overlay.
    window.setTimeout(() => { if (!signal.aborted) endSplitDrag(); }, 0);
  }, options);
  splitDrag.setState({ active: { type, value, key: type === SESSION ? cellKey() : value, effect } });
}

export const dragSession = (e: DragEvent, id: string) => start(e, SESSION, id);
export const dragCell = (e: DragEvent, key: string) => start(e, CELL, key);

export type DropTarget = { key: string } | { id: string };

export function dropZone(e: DragEvent, drag: SplitDrag, target: DropTarget): Zone {
  const { layout, cols } = split.getState();
  const full = drag.type === SESSION && !!layout && cells(layout).length >= MAX_CELLS;
  const { x, y, width: w, height: h } = e.currentTarget.getBoundingClientRect();
  const zone = zoneAt({ x, y, w, h }, e.clientX, e.clientY, full);
  if (zone === 'center') return zone;

  const current = 'id' in target ? target.id : null;
  const preview = layout ? alignSingleSession(layout, current) : current ? single(current) : null;
  return preview && dropAt(preview, cols, drag, target, zone) === 'full' ? 'center' : zone;
}

export function dropLabel(drag: SplitDrag, center: boolean) {
  if (drag.type === SESSION) return center ? 'split.dropHere' : 'split.dropSplit';
  return center ? 'split.dropSwap' : 'split.dropMove';
}

export function canDrop(e: DragEvent, drag: SplitDrag, target: DropTarget) {
  return e.dataTransfer.types.includes(drag.type) &&
    (drag.type === SESSION || ('key' in target && target.key !== drag.value));
}

export function applyDrop(e: DragEvent, drag: SplitDrag, target: DropTarget): boolean {
  if (e.dataTransfer.getData(drag.type) !== drag.value) return true;
  const zone = dropZone(e, drag, target);
  return actOnSplit('id' in target ? target.id : null, (l, cols) => dropAt(l, cols, drag, target, zone));
}

function dropAt(layout: Layout, cols: number, drag: SplitDrag, target: DropTarget, zone: Zone) {
  const key = 'key' in target ? target.key : holding(layout, target.id);
  if (key === null) return layout;
  if (drag.type === SESSION) return drop(layout, { key: drag.key, kind: 'session', id: drag.value }, key, zone, cols);
  const source = cells(layout).find(cell => cell.key === drag.key);
  if (!source) return layout;
  return zone === 'center' ? swap(layout, source.key, key) : drop(layout, source, key, zone, cols);
}
