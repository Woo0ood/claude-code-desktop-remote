import { memo, useCallback, useId, useLayoutEffect, useRef, useState, type CSSProperties, type PointerEvent, type Ref, type SyntheticEvent } from 'react';
import { useParams } from 'react-router';
import { duoInner } from '../../domain/install';
import { effectiveWidths, maxCols, MIN_H, MIN_W, resizeCols, resizeRow, shown, type Cell, type Layout } from '../../domain/split';
import { isSplit, split } from '../../domain/split-store';
import { useT } from '../../i18n';
import { IconButton } from '../../ui/button';
import { PageHead } from '../../ui/page';
import { useWide } from '../../ui/wide';
import { SessionPage, SessionView, type SessionPageProps } from '../session/session-page';
import { CellContext } from './cell';
import { closeCell } from './commands';
import { dragCell } from './drag';
import { DropOverlay } from './drop-overlay';
import { NewTaskCell } from './new-task-cell';
import { useSplitRoute } from './route';
import './split.css';

type Size = { width: number; height: number };
const zero: Size = { width: 0, height: 0 };
const COLS_SETTLE_MS = 100;
const KEY_STEP = 16;
const SPLIT_GAP = 6;

export function SplitPage({ aside, ...props }: SessionPageProps) {
  const { id } = useParams(), wide = useWide(), layout = split(s => s.layout);
  const [size, setSize] = useState(zero);
  useSplitRoute(id ?? null);

  const measure = useCallback((main: HTMLElement | null) => {
    if (!main) return;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const updateSize = ({ width, height }: Size) => {
      setSize(previous => previous.width === width && previous.height === height ? previous : { width, height });
      return maxCols(width, SPLIT_GAP);
    };
    split.getState().setCols(updateSize(main.getBoundingClientRect()));
    if (typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(entries => {
      const entry = entries[0];
      if (!entry) return;
      // ResizeObserver excludes padding. Keep size in the same coordinates as the initial measurement.
      const padding = main.classList.contains('split') ? 2 * SPLIT_GAP : 0;
      const capacity = updateSize({ width: entry.contentRect.width + padding, height: entry.contentRect.height + padding });
      clearTimeout(timer);
      // Keep the same sessions mounted while the sidebar animates.
      if (capacity !== split.getState().cols) timer = setTimeout(() => split.getState().setCols(capacity), COLS_SETTLE_MS);
    });
    observer.observe(main);
    return () => { clearTimeout(timer); observer.disconnect(); };
  }, []);

  const lone = layout?.cols[0]?.cells[0];
  if (wide && !isSplit(layout) && lone?.kind === 'new') {
    return <main id="main" className="grp" ref={measure}><LoneNewTask cell={lone} /></main>;
  }

  // The plain page uses <main> for the session itself. The split page needs a grid with keyed sections.
  // Crossing this boundary remounts the session to preserve the plain page's exact DOM.
  return wide && layout && isSplit(layout)
    ? <SplitView {...props} layout={layout} size={size} mainRef={measure} />
    : <SessionPage {...props} aside={aside} mainRef={wide ? measure : undefined} />;
}

function LoneNewTask({ cell }: { cell: Extract<Cell, { kind: 'new' }> }) {
  const t = useT();
  return <><PageHead title={t('start.sessionTitle')} /><NewTaskCell cell={cell} /></>;
}

const cellId = (key: string) => 'split-cell-' + encodeURIComponent(key);
type SplitSessionProps = Omit<SessionPageProps, 'aside'>;
type CellProps = SplitSessionProps & {
  cell: Cell;
  focused: boolean;
  showSide: boolean;
  /** This cell is the top one of the rightmost visible column: it reaches the screen's top-right corner, where the
   *  wide-layout floating status pill sits and the safe-area inset applies. A cell below it does not. */
  screenCorner: boolean;
  column: number;
  top: number;
  height: number;
};

const SplitCell = memo(function SplitCell({ cell, focused, showSide, screenCorner, column, top, height, deck, head, tools }: CellProps) {
  const t = useT(), titleId = useId();
  const section = useRef<HTMLElement>(null), pressed = useRef(false);
  const sessionId = cell.kind === 'session' ? cell.id : null;
  useLayoutEffect(() => {
    const fromPointer = pressed.current;
    pressed.current = false;
    const el = section.current, active = document.activeElement;
    if (!focused || fromPointer || !el || el.contains(active) || active?.closest('[role="dialog"]')) return;
    const composer = duoInner() ? null : el.querySelector<HTMLTextAreaElement>('.in textarea:not([aria-hidden="true"]):enabled');
    (composer ?? el).focus({ preventScroll: true });
  }, [focused, sessionId]);

  const focus = (event: SyntheticEvent<HTMLElement>) => {
    const target = event.target;
    if (!(target instanceof Element) || !event.currentTarget.contains(target) || target.closest('[data-split-action]')) return;
    split.getState().act(l => {
      if (l.focus === cell.key) return l;
      pressed.current = event.type === 'pointerdown';
      return { ...l, focus: cell.key };
    });
  };
  const grip = <span className="split-grip" aria-hidden="true" data-split-action="" draggable
    onDragStart={e => dragCell(e, cell.key)} />;
  const dismiss = (title: string) => <IconButton icon="x" data-split-action="" label={title ? t('split.closeSession', { title }) : t('split.closeCell')}
    onPointerDown={e => { if (e.button === 0) e.preventDefault(); }}
    onClick={() => closeCell(cell.key)} />;
  return (
    <CellContext.Provider value={{ key: cell.key, focused }}>
      <section ref={section} className="cell" id={cellId(cell.key)} data-cell={cell.key} data-screen-corner={screenCorner ? '' : undefined}
        aria-current={focused || undefined} aria-labelledby={titleId} tabIndex={-1} style={{ gridColumn: column, marginTop: top, height }}
        onPointerDownCapture={focus} onFocusCapture={focus}>
        {cell.kind === 'session'
          ? <SessionView id={cell.id} deck={deck} head={head} tools={tools} headStart={grip} headEnd={dismiss} titleId={titleId} showSide={showSide} />
          : <>
            <PageHead title={t('start.sessionTitle')} leading={grip} titleId={titleId} showSide={showSide}>{dismiss(t('start.sessionTitle'))}</PageHead>
            <NewTaskCell cell={cell} />
          </>}
        {focused && <span className="split-focus" aria-hidden="true" />}
        <DropOverlay target={{ key: cell.key }} />
      </section>
    </CellContext.Provider>
  );
});

type DividerProps = {
  vertical?: boolean;
  column: number;
  offset?: number;
  label: string;
  controls: string;
  min: number;
  value: number;
  max: number;
  onResize: (delta: number) => void;
};

function Divider({ vertical, column, offset, label, controls, min, value, max, onResize }: DividerProps) {
  const grabOffset = useRef(0);
  function distanceFromEdge(e: PointerEvent<HTMLDivElement>) {
    const bounds = e.currentTarget.getBoundingClientRect();
    return vertical ? e.clientX - bounds.left : e.clientY - bounds.top;
  }
  return (
    <div className="split-divider" role="separator" aria-orientation={vertical ? 'vertical' : 'horizontal'}
      aria-label={label} aria-controls={controls} aria-valuemin={Math.round(min)} aria-valuenow={Math.round(value)} aria-valuemax={Math.round(max)}
      tabIndex={0} style={{ gridColumn: `${column} / ${column + 1}`, top: offset }}
      onKeyDown={e => {
        if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
        const decrease = vertical ? 'ArrowLeft' : 'ArrowUp', increase = vertical ? 'ArrowRight' : 'ArrowDown';
        if (e.key !== decrease && e.key !== increase && e.key !== 'Home' && e.key !== 'End') return;
        e.preventDefault();
        onResize(e.key === 'Home' ? min - value : e.key === 'End' ? max - value : e.key === decrease ? -KEY_STEP : KEY_STEP);
      }}
      onPointerDown={e => {
        if (!e.isPrimary || e.button !== 0) return;
        e.preventDefault();
        grabOffset.current = distanceFromEdge(e);
        e.currentTarget.setPointerCapture(e.pointerId);
      }}
      onPointerMove={e => {
        if (!e.currentTarget.hasPointerCapture(e.pointerId)) return;
        const delta = distanceFromEdge(e) - grabOffset.current;
        if (delta) onResize(delta);
      }} />
  );
}

export function SplitView({ layout, size, mainRef, ...props }: SplitSessionProps & { layout: Layout; size: Size; mainRef: Ref<HTMLElement> }) {
  const t = useT(), cols = split(s => s.cols);
  const visible = shown(layout, cols);
  const columnsWidth = Math.max(size.width - (visible.length + 1) * SPLIT_GAP, visible.length * MIN_W);
  const widths = effectiveWidths(layout, visible, columnsWidth);
  const hasStack = visible.some(at => layout.cols[at]!.cells.length === 2);
  const height = Math.max(size.height - 2 * SPLIT_GAP, hasStack ? 2 * MIN_H + SPLIT_GAP : MIN_H);
  const capacity = maxCols(size.width, SPLIT_GAP);
  const tracks: CSSProperties & { '--split-gap': string } = {
    '--split-gap': `${SPLIT_GAP}px`,
    gridTemplateColumns: widths.map(width => `${width}px`).join(' '),
    gridTemplateRows: `${height}px`,
  };
  return (
    <main id="main" className="split" ref={mainRef} style={tracks}>
      {visible.flatMap((at, i) => {
        const col = layout.cols[at]!, column = i + 1;
        const stacked = col.cells.length === 2;
        const rowsHeight = stacked ? height - SPLIT_GAP : height;
        const top = stacked ? Math.max(MIN_H, Math.min(rowsHeight - MIN_H, col.split * rowsHeight)) : height;
        const cellWidth = widths[i]!, nextWidth = widths[i + 1];
        const content = col.cells.map((cell, row) =>
          <SplitCell key={cell.key} cell={cell} focused={cell.key === layout.focus} showSide={i === 0 && row === 0} screenCorner={i === visible.length - 1 && row === 0}
            column={column} top={row === 0 ? 0 : top + SPLIT_GAP} height={row === 0 ? top : rowsHeight - top} {...props} />);
        const vertical = nextWidth !== undefined && (
          <Divider key={`columns:${at}`} vertical column={column + 1} label={t('split.resizeColumns', { column })}
            controls={col.cells.map(cell => cellId(cell.key)).join(' ')} min={MIN_W} value={cellWidth} max={cellWidth + nextWidth - MIN_W}
            onResize={dx => split.getState().act(l =>
              Math.min(l.cols.length, capacity) === visible.length ? resizeCols(l, at, dx, columnsWidth, capacity) : l)} />
        );
        const horizontal = stacked && (
          <Divider key={`rows:${at}`} column={column} offset={top + SPLIT_GAP / 2} label={t('split.resizeRows', { column })}
            controls={cellId(col.cells[0]!.key)} min={MIN_H} value={top} max={rowsHeight - MIN_H}
            onResize={dy => split.getState().act(l => resizeRow(l, at, dy + top - l.cols[at]!.split * rowsHeight, rowsHeight))} />
        );
        return [...content, vertical, horizontal];
      })}
    </main>
  );
}
