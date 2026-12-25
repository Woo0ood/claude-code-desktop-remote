// The narrowest a split column may be. 320 lets two columns share a 683px main area (a Duo inner screen with
// the session sidebar open); the composer row compacts itself below 336px (see composer-row.css).
export const MAX_CELLS = 4, MIN_W = 320, MIN_H = 240;

export type Cell = { key: string; kind: 'session'; id: string } | { key: string; kind: 'new' };
export type Column = { cells: Cell[]; split: number };
export type Layout = {
  cols: Column[];
  widths: number[];
  focus: string;
  closed: { cell: Cell; col: number; row: number } | null;
};
export type Dir = 'left' | 'right' | 'up' | 'down';
export type Zone = 'left' | 'right' | 'top' | 'bottom' | 'center';

// A row-0 close can either remove a column or leave its bottom cell behind.
type Closed = NonNullable<Layout['closed']> & { removedColumn?: true };
type Position = { col: number; row: number };

const column = (cells: Cell[]): Column => ({ cells, split: 0.5 });
const colLimit = (n: number) => Math.max(1, Math.min(MAX_CELLS, Math.floor(n) || 1));

export function cellKey(): string {
  if (typeof crypto.randomUUID === 'function') return crypto.randomUUID();
  // Plain HTTP still has Web Crypto's random bytes.
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  bytes[6] = (bytes[6]! & 0x0f) | 0x40;
  bytes[8] = (bytes[8]! & 0x3f) | 0x80;
  const hex = Array.from(bytes, byte => byte.toString(16).padStart(2, '0')).join('');
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
}

export function single(id: string): Layout {
  const key = cellKey();
  return { cols: [column([{ key, kind: 'session', id }])], widths: [1], focus: key, closed: null };
}

export function cells(l: Layout): Cell[] {
  return l.cols.flatMap(col => col.cells);
}

export function holding(l: Layout, id: string): string | null {
  return cells(l).find(cell => cell.kind === 'session' && cell.id === id)?.key ?? null;
}

export function maxCols(width: number, gap = 0): number {
  return colLimit((width - gap) / (MIN_W + gap));
}

function position(l: Layout, key: string): Position | undefined {
  for (const [col, entry] of l.cols.entries()) {
    const row = entry.cells.findIndex(cell => cell.key === key);
    if (row !== -1) return { col, row };
  }
}

function focusOn(l: Layout, key: string): Layout {
  return key === l.focus ? l : { ...l, focus: key };
}

function withColumns(l: Layout, cols: Column[], focus: string): Layout {
  const widths = cols.length === l.cols.length ? l.widths : cols.map(() => 1 / cols.length);
  return { ...l, cols, widths, focus };
}

function replace(l: Layout, target: Position, cell: Cell): Layout {
  const col = l.cols[target.col]!;
  const updated = { ...col, cells: col.cells.with(target.row, cell) };
  return withColumns(l, l.cols.with(target.col, updated), cell.key);
}

export function place(l: Layout, id: string): Layout {
  const existing = holding(l, id);
  if (existing !== null) return focusOn(l, existing);
  return replace(l, position(l, l.focus)!, { key: l.focus, kind: 'session', id });
}

function insertColumn(l: Layout, cols: Column[], at: number, cell: Cell): Layout {
  return withColumns(l, cols.toSpliced(at, 0, column([cell])), cell.key);
}

function insertRow(l: Layout, cols: Column[], col: number, row: number, cell: Cell): Layout {
  const updated = column(cols[col]!.cells.toSpliced(row, 0, cell));
  return withColumns(l, cols.with(col, updated), cell.key);
}

export function open(l: Layout, cell: Cell, where: 'right' | 'below', cols: number): Layout | 'full' {
  const existing = cell.kind === 'session' ? holding(l, cell.id) : null;
  if (existing !== null) return focusOn(l, existing);
  if (position(l, cell.key)) return focusOn(l, cell.key);
  if (cells(l).length >= MAX_CELLS) return 'full';

  const { col } = position(l, l.focus)!;
  const roomBelow = l.cols[col]!.cells.length === 1;
  if (where === 'below' && roomBelow) return insertRow(l, l.cols, col, 1, cell);
  if (l.cols.length < colLimit(cols)) return insertColumn(l, l.cols, col + 1, cell);
  const available = roomBelow ? col : l.cols.findIndex(c => c.cells.length === 1);
  return available === -1 ? 'full' : insertRow(l, l.cols, available, 1, cell);
}

function withoutCell(cols: Column[], { col, row }: Position): Column[] {
  const remaining = cols[col]!.cells.toSpliced(row, 1);
  return remaining.length ? cols.with(col, column(remaining)) : cols.toSpliced(col, 1);
}

export function close(l: Layout, key: string): Layout {
  const target = position(l, key);
  if (!target || cells(l).length === 1) return l;
  const { col, row } = target;
  const here = l.cols[col]!.cells;
  const focus = key !== l.focus ? l.focus
    : (here[1 - row] ?? l.cols[col - 1]?.cells[0] ?? l.cols[col + 1]!.cells[0]!).key;
  const closed: Closed = { cell: here[row]!, col, row };
  if (here.length === 1) closed.removedColumn = true;
  return { ...withColumns(l, withoutCell(l.cols, target), focus), closed };
}

export function reopen(l: Layout, cols: number): Layout | 'full' {
  const closed = l.closed as Closed | null;
  if (!closed) return l;
  const { cell, col, row, removedColumn } = closed;
  const existing = cell.kind === 'session' ? holding(l, cell.id) : null;
  const current = existing ?? (position(l, cell.key) ? cell.key : null);
  if (current !== null) return { ...l, closed: null, focus: current };
  if (cells(l).length >= MAX_CELLS) return 'full';

  const base = { ...l, closed: null };
  if (removedColumn) {
    if (col <= l.cols.length && l.cols.length < colLimit(cols)) {
      return insertColumn(base, l.cols, col, cell);
    }
  } else if (l.cols[col]?.cells.length === 1) {
    return insertRow(base, l.cols, col, row, cell);
  }
  return open(base, cell, 'right', cols);
}

export function move(l: Layout, key: string, dir: Dir): Layout {
  const from = position(l, key);
  if (!from) return l;
  const { col, row } = from;
  const source = l.cols[col]!;
  if (dir === 'left' || dir === 'right') {
    const at = col + (dir === 'left' ? -1 : 1);
    const neighbor = l.cols[at];
    if (!neighbor) return l;
    return withColumns(l, l.cols.with(col, neighbor).with(at, source), key);
  }

  if (source.cells.length === 2) {
    const neighbor = source.cells[row + (dir === 'up' ? -1 : 1)];
    return neighbor ? swap(l, key, neighbor.key) : l;
  }
  const at = col > 0 ? col - 1 : col + 1;
  const neighbor = l.cols[at];
  if (neighbor?.cells.length !== 1) return l;
  const cols = withoutCell(l.cols, from);
  return insertRow(l, cols, at > col ? at - 1 : at, dir === 'up' ? 0 : 1, source.cells[row]!);
}

export function swap(l: Layout, a: string, b: string): Layout {
  const from = position(l, a), to = position(l, b);
  if (a === b || !from || !to) return l;
  const first = l.cols[from.col]!.cells[from.row]!, second = l.cols[to.col]!.cells[to.row]!;
  return replace(replace(l, from, second), to, first);
}

export function drop(l: Layout, cell: Cell, target: string, zone: Zone, cols: number): Layout | 'full' {
  const to = position(l, target);
  if (!to || cell.key === target) return l;

  const from = position(l, cell.key);
  const existing = cell.kind === 'session' ? holding(l, cell.id) : null;
  if (existing !== null && existing !== cell.key) return focusOn(l, existing);
  if (zone === 'center') {
    return from ? swap(l, cell.key, target) : replace(l, to, { ...cell, key: target });
  }
  if (!from && cells(l).length >= MAX_CELLS) return 'full';

  const remaining = from ? withoutCell(l.cols, from) : l.cols;
  const { col, row } = position({ ...l, cols: remaining }, target)!;
  const moving = from ? l.cols[from.col]!.cells[from.row]! : cell;
  if (zone === 'left' || zone === 'right') {
    if (remaining.length >= Math.max(l.cols.length, colLimit(cols))) return 'full';
    return insertColumn(l, remaining, col + (zone === 'right' ? 1 : 0), moving);
  }
  if (remaining[col]!.cells.length === 2) return 'full';
  return insertRow(l, remaining, col, row + (zone === 'bottom' ? 1 : 0), moving);
}

export function focusTo(l: Layout, dir: Dir): Layout {
  const { col, row } = position(l, l.focus)!;
  const vertical = dir === 'up' || dir === 'down';
  const step = dir === 'up' || dir === 'left' ? -1 : 1;
  const next = vertical
    ? l.cols[col]!.cells[row + step]
    : l.cols[col + step]?.cells[Math.min(row, l.cols[col + step]!.cells.length - 1)];
  return next ? focusOn(l, next.key) : l;
}

export function focusStep(l: Layout, step: 1 | -1): Layout {
  const order = cells(l);
  const current = order.findIndex(cell => cell.key === l.focus);
  const next = (current + step + order.length) % order.length;
  return focusOn(l, order[next]!.key);
}

export function shown(l: Layout, cols: number): number[] {
  const visible = l.cols.map((_, at) => at);
  const focused = position(l, l.focus)!.col;
  const limit = colLimit(cols);
  for (let at = visible.length - 1; at >= 0 && visible.length > limit; at--) {
    if (at !== focused) visible.splice(at, 1);
  }
  return visible;
}

export function effectiveWidths(l: Layout, cols: number[], width: number): number[] {
  if (!cols.length) return [];
  if (cols.length === 1) return [width];

  const shares = cols.map(col => l.widths[col]!);
  const sorted = shares.map((share, i) => ({ share, i })).sort((a, b) => a.share - b.share);
  const min = width >= cols.length * MIN_W ? MIN_W : 0;
  const pixels = Array<number>(cols.length);
  let available = width;
  let shareLeft = shares.reduce((sum, share) => sum + share, 0);
  const largest = sorted.pop()!;
  for (const { share, i } of sorted) {
    const ideal = available * share / shareLeft;
    pixels[i] = Math.max(min, ideal);
    available -= pixels[i]!;
    shareLeft -= share;
  }
  pixels[largest.i] = Math.max(min, available);
  return pixels;
}

export function resizeCols(l: Layout, at: number, dx: number, width: number, capacity = maxCols(width)): Layout {
  if (!Number.isFinite(dx) || !Number.isFinite(width)) return l;
  const visible = shown(l, capacity);
  const divider = visible.indexOf(at);
  if (divider === -1 || divider === visible.length - 1) return l;

  const share = visible.reduce((sum, col) => sum + l.widths[col]!, 0);
  const pixels = effectiveWidths(l, visible, width);

  const left = pixels[divider]!, right = pixels[divider + 1]!;
  const delta = Math.max(MIN_W - left, Math.min(right - MIN_W, dx));
  if (delta === 0 && visible.every(col => l.widths[col]! / share * width >= MIN_W)) return l;
  pixels[divider] = left + delta;
  pixels[divider + 1] = right - delta;
  const widths = l.widths.slice();
  for (const [i, col] of visible.entries()) widths[col] = pixels[i]! / width * share;
  return { ...l, widths };
}

export function resizeRow(l: Layout, col: number, dy: number, height: number): Layout {
  const entry = l.cols[col];
  if (entry?.cells.length !== 2 || height < 2 * MIN_H || !Number.isFinite(height) || !Number.isFinite(dy)) return l;
  const split = Math.max(MIN_H, Math.min(height - MIN_H, entry.split * height + dy)) / height;
  return split === entry.split ? l : { ...l, cols: l.cols.with(col, { ...entry, split }) };
}

export function prune(l: Layout, alive: (id: string) => boolean): Layout | null {
  const keep = (cell: Cell) => cell.kind === 'new' || alive(cell.id);
  const surviving = l.cols.map(entry => {
    const remaining = entry.cells.filter(keep);
    return remaining.length === entry.cells.length ? entry : column(remaining);
  });
  const cols = surviving.filter(col => col.cells.length);
  if (!cols.length) return null;

  const { col } = position(l, l.focus)!;
  const here = surviving[col]!.cells;
  const focus = here.find(cell => cell.key === l.focus)?.key
    ?? here[0]?.key
    ?? surviving.slice(0, col).findLast(c => c.cells.length)?.cells[0]?.key
    ?? surviving.slice(col + 1).find(c => c.cells.length)!.cells[0]!.key;
  const closed = l.closed && keep(l.closed.cell) ? l.closed : null;
  if (cols.length === l.cols.length && cols.every((c, i) => c === l.cols[i]) && closed === l.closed) return l;
  return { ...withColumns(l, cols, focus), closed };
}

export function zoneAt(rect: { x: number; y: number; w: number; h: number }, x: number, y: number, full: boolean): Zone {
  if (full || rect.w <= 0 || rect.h <= 0) return 'center';
  const across = (x - rect.x) / rect.w, down = (y - rect.y) / rect.h;
  const horizontal = Math.min(across, 1 - across), vertical = Math.min(down, 1 - down);
  if (horizontal <= 0.2 && horizontal <= vertical) return across <= 0.5 ? 'left' : 'right';
  if (vertical <= 0.2) return down <= 0.5 ? 'top' : 'bottom';
  return 'center';
}
