import { useRef, type ReactNode } from 'react';
import type { SlimSession } from '../../api/types';
import { panel } from '../../domain/panel';
import { stars } from '../../domain/stars';
import { useT } from '../../i18n';
import { IconButton } from '../../ui/button';
import { copyText } from '../../ui/copy';
import { useGo } from '../../ui/go';
import { Menu, MenuItem, MenuLine } from '../../ui/menu';
import { toast } from '../../ui/toast';
import { useWide } from '../../ui/wide';
import { PaneItems } from '../panes';
import { useForkSession } from '../rewind/rewind';
import { focusSideCell } from '../side/open';
import { useCell } from '../split/cell';

/** Renaming and archiving happen in the session's controls, which say what to expect. */
export function useAsk() {
  const go = useGo(), wide = useWide(), cell = useCell();
  return (id: string, what: 'rename' | 'archive') => {
    const p = panel.getState(), to = `/s/${encodeURIComponent(id)}`;
    setTimeout(() => p.setAsk({ id, what }), 0);   // once the menu has let go of the focus
    if (!wide) go.to(to + '/controls');
    else if (cell) focusSideCell(cell.key);
    else if (window.location.pathname !== to) go.to(to);
  };
}
export function SessionItems({ s }: { s: SlimSession }) {
  const t = useT(), ask = useAsk(), fork = useForkSession(), starred = stars(x => x.ids.has(s.id));
  const copy = () => void copyText(`${window.location.origin}/s/${encodeURIComponent(s.id)}`).then(ok => toast.show({ text: ok ? t('copy.done') : t('copy.failed'), ...(ok ? {} : { tone: 'error' as const }) }));
  return (
    <>
      <PaneItems s={s} />
      <MenuItem icon="star" onPick={() => stars.getState().toggle(s.id)}>{starred ? t('star.remove') : t('star.add')}</MenuItem>
      <MenuItem icon="pen" onPick={() => ask(s.id, 'rename')}>{t('rename.title')}</MenuItem>
      {!s.archived && <MenuItem icon="fork" onPick={() => void fork(s.id)}>{t('fork.session')}</MenuItem>}
      <MenuItem icon="copy" onPick={copy}>{t('menu.link')}</MenuItem>
      {!s.archived && <><MenuLine /><MenuItem icon="box" danger onPick={() => ask(s.id, 'archive')}>{t('archive.title')}</MenuItem></>}
    </>
  );
}
export function MoreButton({ s, children }: { s: SlimSession; children?: ReactNode }) {
  const t = useT(), label = t('menu.more'), cell = useCell();
  const previous = useRef<HTMLElement | null>(null);
  const rememberFocus = () => {
    const active = document.activeElement;
    previous.current = active instanceof HTMLElement && active.closest('.cell[aria-current]') ? active : null;
  };
  const restoreFocus = () => {
    const el = previous.current;
    previous.current = null;
    if (!el?.closest('.cell[aria-current]') || !el.isConnected) return false;
    el.focus({ preventScroll: true });
    return true;
  };
  return <Menu label={label} restoreFocus={cell ? restoreFocus : undefined}
    trigger={<IconButton icon="more" label={label} data-split-action={cell ? '' : undefined}
      onPointerDownCapture={cell ? rememberFocus : undefined} onKeyDownCapture={cell ? () => { previous.current = null; } : undefined} />}>
    <SessionItems s={s} />
    {children}
  </Menu>;
}
