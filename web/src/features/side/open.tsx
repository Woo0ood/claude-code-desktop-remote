import { useContext, type ReactNode } from 'react';
import { Link } from 'react-router';
import { fit, openTab, revealForTab, setOpen, SIDE_MIN, type Tab } from '../../domain/side';
import { side } from '../../domain/side-store';
import { split } from '../../domain/split-store';
import { prPath } from '../pr/api';
import { useCell } from '../split/cell';
import { CellWidth } from './cell-width';
import { sessionPaneKey } from './pane-key';

export function tabHref(id: string, tab: Tab): string {
  const session = '/s/' + encodeURIComponent(id);
  if (tab.kind === 'controls') return session + '/controls';
  if (tab.kind === 'sidechat') return '/s/' + encodeURIComponent(tab.id);
  if (tab.kind === 'pane') return tab.id === 'pr' ? prPath(id, tab.arg) : session + '/' + tab.id;
  return session + '?file=' + encodeURIComponent(tab.path) + (tab.source === 'sent' ? '&sent=1' : tab.artifact ? '&artifact=1' : '');
}

export function focusSideCell(key: string) {
  split.getState().act(layout => layout.focus === key ? layout : { ...layout, focus: key });
}

export function openSideTab(key: string, session: string, tab: Tab, cellWidth: number) {
  const docked = fit(cellWidth, SIDE_MIN).docked;
  side.getState().act(key, session, (state, overlay) => {
    const next = openTab(state, tab, Date.now());
    if (tab.kind === 'controls') return setOpen(next, docked || next.open);
    return docked || !overlay ? revealForTab(next, docked) : next;
  }, docked ? undefined : true);
}

export function useSideOpen(): ((sessionId: string, tab: Tab) => void) | null {
  const cell = useCell();
  const measurement = useContext(CellWidth);
  if (!measurement) return null;
  return (id, tab) => {
    const key = cell?.key ?? sessionPaneKey(split.getState().layout, id);
    openSideTab(key, id, tab, measurement.getState());
    if (cell) focusSideCell(cell.key);
  };
}

export function SideLink({ id, tab, className, replace, children, phoneHref }: {
  id: string; tab: Tab; className?: string; replace?: boolean; children: ReactNode; phoneHref?: string;
}) {
  const open = useSideOpen();
  return <Link to={(!open && phoneHref) || tabHref(id, tab)} className={className} replace={replace} onClick={event => {
    if (!open || event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault();
    open(id, tab);
  }}>{children}</Link>;
}
