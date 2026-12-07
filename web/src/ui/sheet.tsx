import { Dialog } from 'radix-ui';
import { useCallback, useRef, type ReactNode } from 'react';
import { useT } from '../i18n';
import { IconButton } from './button';
import { dragSheet } from './drag';

/** Rises from the bottom on a phone, where it can be pulled; a dialog on a desktop. Focus is kept inside; Escape closes it. */
export function Sheet({ open, onClose, title, full, wide, children }: { open: boolean; onClose: () => void; title: string; full?: boolean; wide?: boolean; children: ReactNode }) {
  const t = useT(), kept = useRef({ title, children }), close = useRef(onClose); close.current = onClose;
  if (open) kept.current = { title, children };   // while it leaves, it still shows what it showed
  const box = useCallback((el: HTMLDivElement | null) => (el ? dragSheet(el, { close: () => close.current(), grows: !full }) : undefined), [full]);
  return (
    <Dialog.Root open={open} onOpenChange={o => { if (!o) onClose(); }}>
      <Dialog.Portal>
        <div id="over" className={open ? undefined : 'bye'}>
          <Dialog.Overlay className="sm1" />
          <Dialog.Content ref={box} className={['ov', full && 'full', wide && 'wide'].filter(Boolean).join(' ')} aria-describedby={undefined} onOpenAutoFocus={e => { e.preventDefault(); (e.currentTarget as HTMLElement).focus({ preventScroll: true }); /* not on the close button, which would look chosen */ }}>
            <i className="gr" aria-hidden="true" />
            <div className="oh"><Dialog.Close asChild><IconButton icon="x" label={t('ui.close')} /></Dialog.Close><Dialog.Title asChild><b className="one">{kept.current.title}</b></Dialog.Title></div>
            <div className="bd">{kept.current.children}</div>
          </Dialog.Content>
        </div>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
