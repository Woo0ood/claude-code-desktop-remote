import { useCallback, useEffect, useLayoutEffect, useRef, useState, type MouseEvent } from 'react';
import { createPortal } from 'react-dom';
import { useT } from '../../i18n';
import { Icon } from '../../ui/icon';
import { useWide } from '../../ui/wide';
import { useStartSideChat } from '../side-chat/side-chat';
import './selection-actions.css';

type Pick = { text: string; top: number; bottom: number; left: number; right: number };

function logOf(node: Node | null): Element | null {
  const el = node?.nodeType === Node.ELEMENT_NODE ? node as Element : node?.parentElement ?? null;
  return el?.closest('.log') ?? null;
}

/** The text picked inside this session's transcript, or null (selections elsewhere do not count). */
function readSelection(session: string): Pick | null {
  const sel = window.getSelection();
  if (!sel || sel.isCollapsed || sel.rangeCount === 0) return null;
  const log = logOf(sel.anchorNode);
  if (!log || log !== logOf(sel.focusNode) || log.getAttribute('data-session') !== session) return null;
  const range = sel.getRangeAt(0);
  const start = range.startContainer, startEl = start.nodeType === Node.ELEMENT_NODE ? start as Element : start.parentElement;
  if (startEl?.closest('textarea, input, .ma')) return null;
  const text = sel.toString().trim();
  if (!text) return null;
  const rect = range.getBoundingClientRect();
  if (!rect.width && !rect.height) return null;
  return { text, top: rect.top, bottom: rect.bottom, left: rect.left, right: rect.right };
}

const same = (a: Pick | null, b: Pick | null) =>
  a === b || (!!a && !!b && a.text === b.text && a.top === b.top && a.bottom === b.bottom && a.left === b.left && a.right === b.right);

/** Text selected in a message: quote it, or ask about it in a side chat. Wide screens get a toolbar by the
 * selection; a phone gets a bar above the composer while the selection is held. */
export function SelectionActions({ session, onQuote }: {
  session: string; onQuote: (text: string) => void;
}) {
  const t = useT(), wide = useWide(), startSideChat = useStartSideChat(session);
  const [pick, setPick] = useState<Pick | null>(null), pickRef = useRef<Pick | null>(null);
  const [busy, setBusy] = useState(false), [dockTop, setDockTop] = useState<number | null>(null);
  // Touching the toolbar collapses the native selection before click; hold the pick until the click lands.
  const hold = useRef(false);

  useEffect(() => {
    let frame = 0;
    const update = () => {
      frame = 0;
      if (hold.current) return;
      const next = readSelection(session);
      pickRef.current = next;
      setPick(prev => (same(prev, next) ? prev : next));
    };
    const schedule = () => { if (!frame) frame = requestAnimationFrame(update); };
    const release = () => { if (hold.current) setTimeout(() => { hold.current = false; update(); }, 0); };
    document.addEventListener('selectionchange', schedule);
    window.addEventListener('scroll', schedule, true);
    window.addEventListener('resize', schedule);
    window.addEventListener('pointerup', release);
    window.addEventListener('pointercancel', release);
    update();
    return () => {
      cancelAnimationFrame(frame);
      document.removeEventListener('selectionchange', schedule);
      window.removeEventListener('scroll', schedule, true);
      window.removeEventListener('resize', schedule);
      window.removeEventListener('pointerup', release);
      window.removeEventListener('pointercancel', release);
    };
  }, [session]);

  // The phone bar sits right above the composer dock; measure it when a selection appears.
  const active = pick !== null;
  useLayoutEffect(() => {
    if (!active || wide) return;
    const dock = document.querySelector<HTMLElement>('.dk');
    setDockTop(dock ? dock.getBoundingClientRect().top : null);
  }, [active, wide]);
  useEffect(() => { if (!pick) setBusy(false); }, [pick]);

  const clear = useCallback(() => {
    window.getSelection()?.removeAllRanges();
    pickRef.current = null;
    setPick(null);
    setBusy(false);
  }, []);

  const quote = () => {
    const text = pickRef.current?.text;
    if (!text || busy) return;
    onQuote(text);
    clear();
  };
  const sideChat = async () => {
    const text = pickRef.current?.text;
    if (!text || busy) return;
    setBusy(true);
    await startSideChat(text);
    if (pickRef.current?.text === text) clear();
  };

  if (!pick) return null;
  const keep = {
    onMouseDown: (e: MouseEvent) => e.preventDefault(),
    onPointerDownCapture: () => { hold.current = true; },
  };
  const buttons = <>
    <button type="button" disabled={busy} onClick={quote}><Icon name="reply" small />{t('quote.selection')}</button>
    <button type="button" disabled={busy} onClick={() => void sideChat()}><Icon name="chat" small />{t('sidechat.action')}</button>
  </>;
  if (wide) {
    const top = pick.top > 56 ? pick.top - 48 : pick.bottom + 10;
    const left = Math.max(8, Math.min(pick.left, window.innerWidth - 210));
    return createPortal(<div className="sel-tool" role="toolbar" aria-label={t('select.actions')} style={{ top, left }} {...keep}>{buttons}</div>, document.body);
  }
  const bottom = dockTop !== null ? window.innerHeight - dockTop + 10 : 96;
  return createPortal(<div className="sel-bar" role="toolbar" aria-label={t('select.actions')} style={{ bottom }} {...keep}>{buttons}</div>, document.body);
}
