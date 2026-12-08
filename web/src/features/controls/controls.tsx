import { useContext, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { runJob } from '../../api/jobs';
import { patchSession } from '../../api/sessions';
import type { SlimSession } from '../../api/types';
import { panel } from '../../domain/panel';
import { PaneLinks } from '../panes';
import { Later } from './sections';
import { stars } from '../../domain/stars';
import { CLIBackend, useT } from '../../i18n';
import { useAct } from '../../ui/act';
import { Button } from '../../ui/button';
import { useGo } from '../../ui/go';
import { toast } from '../../ui/toast';
import { useStop } from './stop';

const IDLE_MS = 260000;   // the server itself waits up to 240 s for the computer to be idle

function Rename({ s, onDone }: { s: SlimSession; onDone: () => void }) {
  const t = useT(), q = useQueryClient(), { busy, run } = useAct(), [name, setName] = useState(s.title), clean = name.trim();
  const save = () => void run(async () => { await runJob('/api/rename', { id: s.id, title: clean }, { timeoutMs: IDLE_MS }); patchSession(q, s.id, { title: clean }); toast.show({ text: t('rename.done') }); onDone(); });
  return (
    <form className="fd" onSubmit={e => { e.preventDefault(); if (clean && clean !== s.title) save(); else onDone(); }}>
      <input className="tf" type="text" autoFocus maxLength={200} value={name} onChange={e => setName(e.target.value)} aria-label={t('rename.label')} disabled={busy} />
      {busy && <p className="hint" role="status">{t('idle.waiting')}</p>}
      <div className="ac"><Button onClick={onDone}>{busy ? t('ui.close') : t('ui.cancel')}</Button><Button kind="primary" type="submit" busy={busy} disabled={!clean}>{t('rename.save')}</Button></div>
    </form>
  );
}
function Archive({ s, onDone }: { s: SlimSession; onDone: () => void }) {
  // Why Claude Desktop holds the archive back: a turn running or waiting, or a reply nobody has read yet.
  const t = useT(), q = useQueryClient(), go = useGo(), { busy, run } = useAct(), [force, setForce] = useState<false | 'busy' | 'unread'>(false);
  const archive = () => void run(async () => {
    await runJob('/api/archive', force ? { id: s.id, force: true } : { id: s.id }, { timeoutMs: IDLE_MS });
    patchSession(q, s.id, { archived: true }); toast.show({ text: t('archive.done') }); go.to('/', { replace: true });
  }, f => {
    if (f.code !== 'PROTECTED' || force) return false;
    setForce(/running|awaiting/i.test(f.detail ?? '') || !/unread/i.test(f.detail ?? '') ? 'busy' : 'unread'); return true;
  });
  return (
    <div className="fd" role="group" aria-label={t('archive.title')}><p>{force === 'unread' ? t('archive.unread') : force ? t('archive.busy') : t('archive.ask')}</p>{busy && <p className="hint" role="status">{t('idle.waiting')}</p>}
      <div className="ac"><Button onClick={onDone}>{busy ? t('ui.close') : t('ui.cancel')}</Button><Button kind="danger" busy={busy} onClick={archive}>{force ? t('archive.force') : t('archive.confirm')}</Button></div></div>
  );
}
export function Controls({ s }: { s: SlimSession }) {
  const t = useT(), starred = stars(x => x.ids.has(s.id)), [mode, setMode] = useState<'rename' | 'archive' | null>(null), stop = useStop(s.id), done = () => setMode(null);
  const cli = useContext(CLIBackend);
  const ask = panel(state => state.ask?.id === s.id ? state.ask : null);
  const top = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => { const b = mode && top.current?.closest('.bd, .sc'); if (b) b.scrollTop = 0; }, [mode]);   // the question is at the top, the button that asks it at the end
  useEffect(() => { if (ask && panel.getState().ask === ask) {
    if (Date.now() < ask.expires) setMode(ask.what);
    panel.getState().setAsk(null);
  } }, [ask]);
  const forms = mode === 'rename' ? <Rename s={s} onDone={done} /> : mode === 'archive' ? <Archive s={s} onDone={done} /> : null;
  return (
    <>
      <div ref={top}>{forms}</div>
      <PaneLinks s={s} />
      <div className="gl"><div className="ln"><span className="grow">{t('controls.folder')}<small className="mono scr">{s.cwd ?? t('controls.noFolder')}</small></span></div></div>
      <Later s={s} />
      {!forms && <div className="gl"><button type="button" className="ln" onClick={() => stars.getState().toggle(s.id)}>{starred ? t('star.remove') : t('star.add')}</button><button type="button" className="ln" onClick={() => setMode('rename')}>{t('rename.title')}</button>
        {s.running && <button type="button" className="ln r" disabled={stop.busy} onClick={cli ? stop.hardStop : stop.stop}>{t('stop.session')}</button>}<button type="button" className="ln r" onClick={() => setMode('archive')}>{t('archive.title')}</button></div>}
    </>
  );
}
