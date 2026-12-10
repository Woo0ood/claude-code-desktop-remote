import { type ReactNode } from 'react';
import { Link, useMatch } from 'react-router';
import type { SlimSession } from '../../api/types';
import { local } from '../../domain/local';
import { setOpen } from '../../domain/side';
import { side, useSide } from '../../domain/side-store';
import { move, type Dir } from '../../domain/split';
import { split } from '../../domain/split-store';
import { useT } from '../../i18n';
import { IconButton } from '../../ui/button';
import { useGo } from '../../ui/go';
import { Icon } from '../../ui/icon';
import { Tip } from '../../ui/tip';
import { MenuItem, MenuLine, MenuSub } from '../../ui/menu';
import { Sheet } from '../../ui/sheet';
import { useWide } from '../../ui/wide';
import { usePaneDocked } from '../side/cell-width';
import { usePaneKey } from '../side/pane-key';
import { actOnSplit, OpenSplitItems } from '../split/actions';
import { useCell } from '../split/cell';
import { closeCell, openNew } from '../split/commands';
import { MoreButton } from './session-menu';

/** The buttons of an open session. */
export function Tools({ s }: { s: SlimSession }) {
  const t = useT(), key = usePaneKey(s.id), shown = useSide(key, s.id);
  const overlay = side(state => key !== null && state.overlay[key] === true);
  const docked = usePaneDocked();
  if (key !== null) {
    const toggle = () => {
      const { act, setOverlay } = side.getState();
      if (!docked) {
        if (side.getState().overlay[key] === true) setOverlay(key, false);
        else act(key, s.id, current => setOpen(current), true);
        return;
      }
      act(key, s.id, current => setOpen(current, !current.open));
      const updated = side.getState().cells[key];
      if (updated?.session === s.id) local.set('ccdr.panel', updated.open);
    };
    return <><MoreButton s={s}><SplitItems id={s.id} /></MoreButton>
      <IconButton data-side-toggle="" icon="side" label={t('controls.title')} on={docked ? shown.open : overlay} onClick={toggle} /></>;
  }
  return <Tip label={t('controls.title')}><Link className="ib" to={`/s/${encodeURIComponent(s.id)}/controls`} aria-label={t('controls.title')}><Icon name="ctl" /></Link></Tip>;
}

const directions = [
  ['left', 'split.moveLeft'], ['right', 'split.moveRight'], ['up', 'split.moveUp'], ['down', 'split.moveDown'],
] as const satisfies readonly (readonly [Dir, string])[];

function SplitItems({ id }: { id: string }) {
  const t = useT(), cell = useCell(), layout = split(s => s.layout);
  return <>
    <MenuLine />
    {cell && layout ? <>
      <MenuSub label={t('split.move')}>
        {directions.map(([dir, label]) => <MenuItem key={dir} disabled={move(layout, cell.key, dir) === layout}
          onPick={() => actOnSplit(id, l => move(l, cell.key, dir))}>{t(label)}</MenuItem>)}
      </MenuSub>
      <MenuItem icon="x" onPick={() => closeCell(cell.key)}>{t('split.closeCell')}</MenuItem>
    </> : <OpenSplitItems onOpen={where => openNew(id, where)} />}
  </>;
}
/** On a phone, controls have an address so Back closes the sheet. */
export function ControlsSheet({ children }: { children: ReactNode }) {
  const t = useT(), wide = useWide(), go = useGo(), m = useMatch('/s/:id/controls');
  if (wide) return null;
  return <Sheet open={!!m} title={t('controls.title')} onClose={() => go.back(`/s/${encodeURIComponent(m?.params.id ?? '')}`)}>{children}</Sheet>;
}
