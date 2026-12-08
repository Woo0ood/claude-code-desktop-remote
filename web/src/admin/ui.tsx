import { useEffect, useRef, useState, type ReactNode } from 'react';
import { asFailure, type Failure } from '../api/errors';
import { useT } from '../i18n';

const paths = {
  home: 'M2.5 8.5 8 3l5.5 5.5M4 7v6h8V7',
  phone: 'M5.6 1.8h4.8a1.1 1.1 0 0 1 1.1 1.1v10.2a1.1 1.1 0 0 1-1.1 1.1H5.6a1.1 1.1 0 0 1-1.1-1.1V2.9a1.1 1.1 0 0 1 1.1-1.1zM7 12h2',
  laptop: 'M3.4 3h9.2a1 1 0 0 1 1 1v6.5H2.4V4a1 1 0 0 1 1-1zM1.5 12.5h13',
  sliders: 'M2.5 4.5h6M11.5 4.5h2M2.5 11.5h2M7.5 11.5h6M10 3v3M6 10v3',
  logs: 'M3 4h10M3 8h10M3 12h6',
  more: 'M3.5 8h.01M8 8h.01M12.5 8h.01',
  bell: 'M8 2.5a3.5 3.5 0 0 1 3.5 3.5v2.5l1 2h-9l1-2V6A3.5 3.5 0 0 1 8 2.5zM6.5 12.5a1.5 1.5 0 0 0 3 0',
  pencil: 'M3 13h2.5L13 5.5 10.5 3 3 10.5z',
  trash: 'M3.5 4.5h9M6.5 4.5V3h3v1.5M5 4.5l.5 8.5h5l.5-8.5',
  chevron: 'M6 4l4 4-4 4',
  copy: 'M5.5 5.5V3.2A.7.7 0 0 1 6.2 2.5h6.6a.7.7 0 0 1 .7.7v6.6a.7.7 0 0 1-.7.7h-2.3M3.2 5.5h6.6a.7.7 0 0 1 .7.7v6.6a.7.7 0 0 1-.7.7H3.2a.7.7 0 0 1-.7-.7V6.2a.7.7 0 0 1 .7-.7z',
  refresh: 'M13 8a5 5 0 1 1-1.5-3.6M13 2.5v2.8h-2.8',
} as const;
export type IconName = keyof typeof paths;

export const Ic = ({ name, bold }: { name: IconName; bold?: boolean }) =>
  <svg className="ic" viewBox="0 0 16 16" aria-hidden="true" style={bold ? { strokeWidth: 2.4 } : undefined}><path d={paths[name]} /></svg>;

export function Section({ title, aside, children }: { title: string; aside?: ReactNode; children: ReactNode }) {
  return <section className="section">
    <div className="section-head"><h2>{title}</h2>{aside && <div className="aside-text">{aside}</div>}</div>
    {children}
  </section>;
}

export function PageHead({ title, hint, meta }: { title: string; hint?: string; meta?: ReactNode }) {
  return <header className="page-head">
    <div><h1>{title}</h1>{hint && <p>{hint}</p>}</div>
    {meta && <div className="meta">{meta}</div>}
  </header>;
}

/** Placeholder rows shaped like the content they stand for. */
export function Skeleton({ rows = 3, height = 54 }: { rows?: number; height?: number }) {
  return <div className="panel rows" aria-busy="true">
    {Array.from({ length: rows }, (_, i) => <div key={i} className="item" style={{ minHeight: height }}>
      <div className="grow"><div className="skeleton" style={{ height: 12, width: `${48 - i * 9}%` }} />
        <div className="skeleton" style={{ height: 10, width: `${70 - i * 12}%`, marginTop: 8 }} /></div>
    </div>)}
  </div>;
}

/** A failed load: what went wrong and a way to try again. */
export function Problem({ text, retry }: { text: string; retry: () => void }) {
  const t = useT();
  return <div className="panel problem" role="alert">
    <span className="dot stop" /><p>{text}</p>
    <button type="button" className="bt sm" onClick={retry}><Ic name="refresh" />{t('admin.retry')}</button>
  </div>;
}

/** "Saved" shows for a moment after a successful save. */
export function useSavedFlash(): [boolean, () => void] {
  const [on, setOn] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);
  return [on, () => { setOn(true); clearTimeout(timer.current); timer.current = setTimeout(() => setOn(false), 1600); }];
}

/** Saves one value when it is committed; keeps the draft and an inline error when the save fails. */
export function useAutoSave<V>(saved: V, save: (value: V) => Promise<void>, describe: (f: Failure) => string) {
  const [draft, setDraft] = useState<V | null>(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [flash, showFlash] = useSavedFlash();
  const value = draft ?? saved;
  const commit = async (next: V = value) => {
    if (Object.is(next, saved) || busy) { setDraft(null); setError(''); return; }
    setBusy(true);
    try {
      await save(next);
      setDraft(null); setError(''); showFlash();
    } catch (e) {
      setDraft(next); setError(describe(asFailure(e)));
    } finally { setBusy(false); }
  };
  return { value, set: (v: V) => { setDraft(v); setError(''); }, commit, error, busy, flash };
}
