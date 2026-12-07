import { useCallback, useRef, type ReactNode } from 'react';
import { useT } from '../i18n';
import { IconButton } from './button';
import { dragSheet } from './drag';
import { useGo } from './go';
import { SideButton } from './side';
import { useWide } from './wide';

/** The bar above a page: floating buttons, with the name between them on a phone and beside them on a desktop. */
export function PageHead({ title, sub, back, leading, titleId, showSide = true, subtitleLink, children }: { title: string; sub?: string; back?: ReactNode; leading?: ReactNode; titleId?: string; showSide?: boolean; subtitleLink?: ReactNode; children?: ReactNode }) {
  const t = useT(), go = useGo(), wide = useWide();
  return <header className="hd">{wide ? showSide && <SideButton /> : back ?? <IconButton icon="back" label={t('ui.back')} onClick={() => go.back('/')} />}{leading}<div className="m1"><h1 className="one" id={titleId}>{title}</h1>{subtitleLink}{sub && <span className="one">{sub}</span>}</div>{children ?? (wide ? null : <span className="ib0" />)}</header>;
}
/** A page of its own on a desktop; on a phone a sheet over the list, put away by pulling it down. */
export function SheetPage({ title, parent, tools, children }: { title: string; parent?: string; tools?: ReactNode; children: ReactNode }) {
  const t = useT(), go = useGo(), wide = useWide(), el = useRef<HTMLElement | null>(null), down = go.down;
  const box = useCallback((e: HTMLElement | null) => { el.current = e; return e ? dragSheet(e, { close: () => down(e) }) : undefined; }, [down]);
  return (
    <main id="main" className="grp" ref={box}>{!wide && <i className="gr" aria-hidden="true" />}
      <PageHead title={title} back={parent ? <IconButton icon="back" label={t('ui.back')} onClick={() => go.back(parent)} /> : <IconButton icon="x" label={t('ui.close')} onClick={() => down(el.current)} />}>{tools}</PageHead>
      {children}
    </main>
  );
}
