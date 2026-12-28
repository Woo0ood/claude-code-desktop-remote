import { Dialog } from 'radix-ui';
import { useCallback, useLayoutEffect, useRef, type ReactNode } from 'react';
import { useT } from '../i18n';
import { IconButton } from './button';
import { dragSheet } from './drag';

type Look = { h: number; left: string; right: string; bottom: string; radius: string; bg: string };
// The one move a swapped page makes; height slides in pixels because auto and calc cannot interpolate.
const MOVE = 'height .45s var(--sp), left .4s var(--sp), right .4s var(--sp), bottom .4s var(--sp), border-radius .4s var(--sp), background .4s var(--sp)';

/** Rises from the bottom on a phone, where it can be pulled; a dialog on a desktop. Focus is kept inside; Escape closes it.
 *  Given `onBack`, the sheet is a page of a menu: back returns to that menu and the close button moves to the right.
 *  Given `page`, changing it while the sheet is open swaps the page inside the same sheet: the card slides from the
 *  old page's size and ground to the new one's, instead of closing and another sheet rising. */
export function Sheet({ open, onClose, onBack, title, full, wide, page, tall, onTall, children }: { open: boolean; onClose: () => void; onBack?: () => void; title: string; full?: boolean; wide?: boolean; page?: string; tall?: boolean; onTall?: (tall: boolean) => void; children: ReactNode }) {
  const t = useT(), kept = useRef({ title, children }), close = useRef(onClose); close.current = onClose;
  if (open) kept.current = { title, children };   // while it leaves, it still shows what it showed
  const content = useRef<HTMLDivElement | null>(null), seen = useRef<string | undefined>(undefined), move = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  // The card as it stands before this render touches the DOM.
  const look = useRef<Look | null>(null);
  if (open && content.current) {
    const el = content.current, cs = getComputedStyle(el);
    look.current = { h: el.offsetHeight, left: cs.left, right: cs.right, bottom: cs.bottom, radius: cs.borderRadius, bg: cs.backgroundColor };
  }
  const fullNow = useRef(!!full); fullNow.current = !!full;
  const tallNow = useRef(!!tall); tallNow.current = !!tall;
  const tallChange = useRef(onTall); tallChange.current = onTall;
  const box = useCallback((el: HTMLDivElement | null) => {
    content.current = el; if (!el) return;
    if (tallNow.current) el.dataset.tall = '';   // opened again where it was last left: pulled up
    const off = dragSheet(el, { close: () => close.current(), grows: () => !fullNow.current, onTall: v => tallChange.current?.(v) });
    return () => { off(); if (content.current === el) content.current = null; };
  }, []);
  useLayoutEffect(() => {
    const from = look.current; look.current = null;
    if (!open) { seen.current = undefined; return; }
    const el = content.current; if (!el) { seen.current = page; return; }
    const changed = seen.current !== undefined && seen.current !== page; seen.current = page;
    if (!changed || !from) return;
    // Hold the old card for one frame (transitions off), read where the stylesheet puts the new page, then release
    // the old values through the moves above; the height is given in pixels so it can slide.
    el.style.transition = 'none';
    el.style.height = ''; el.style.maxHeight = ''; el.style.left = ''; el.style.right = ''; el.style.bottom = ''; el.style.borderRadius = ''; el.style.backgroundColor = '';
    const to = el.offsetHeight;
    el.style.height = `${from.h}px`; el.style.maxHeight = `${Math.max(from.h, to)}px`;
    el.style.left = from.left; el.style.right = from.right; el.style.bottom = from.bottom; el.style.borderRadius = from.radius; el.style.backgroundColor = from.bg;
    void el.offsetHeight;
    el.style.transition = MOVE;
    el.style.left = ''; el.style.right = ''; el.style.bottom = ''; el.style.borderRadius = ''; el.style.backgroundColor = '';
    el.style.height = `${to}px`;
    clearTimeout(move.current);
    const done = `${to}px`;
    move.current = setTimeout(() => {
      if (el.style.height !== done || el.style.transition !== MOVE) return;
      // Hand the height back to the stylesheet without a transition: the small sheet's cap differs from the
      // pinned max-height, and letting it transition would start a second, unasked-for slide.
      el.style.transition = 'none';
      el.style.height = ''; el.style.maxHeight = '';
      void el.offsetHeight;
      el.style.transition = '';
    }, 500);
  });
  const x = <Dialog.Close asChild><IconButton icon="x" label={t('ui.close')} /></Dialog.Close>;
  return (
    <Dialog.Root open={open} onOpenChange={o => { if (!o) onClose(); }}>
      <Dialog.Portal>
        <div id="over" className={open ? undefined : 'bye'}>
          <Dialog.Overlay className="sm1" />
          <Dialog.Content ref={box} className={['ov', full && 'full', wide && 'wide'].filter(Boolean).join(' ')} aria-describedby={undefined} onOpenAutoFocus={e => { e.preventDefault(); (e.currentTarget as HTMLElement).focus({ preventScroll: true }); /* not on the close button, which would look chosen */ }}>
            <i className="gr" aria-hidden="true" />
            <div className={onBack ? 'oh back' : 'oh'}>
              {onBack ? <IconButton icon="back" label={t('ui.back')} onClick={onBack} /> : x}
              <Dialog.Title asChild><b className="one">{kept.current.title}</b></Dialog.Title>
              {onBack && x}
            </div>
            <div className="bd">{kept.current.children}</div>
          </Dialog.Content>
        </div>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
