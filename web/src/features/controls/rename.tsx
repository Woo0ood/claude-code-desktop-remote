import { useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { runJob } from '../../api/jobs';
import { patchSession } from '../../api/sessions';
import type { SlimSession } from '../../api/types';
import { useT } from '../../i18n';
import { useAct } from '../../ui/act';
import { Button } from '../../ui/button';
import { toast } from '../../ui/toast';

const IDLE_MS = 260000;   // the server itself waits up to 240 s for the computer to be idle

/** The rename form: a field that saves through /api/rename. A side chat's name is written straight to the
 *  session record; a named session goes through Claude's own sidebar rename. */
export function Rename({ s, onDone, onSaved, initial }: { s: SlimSession; onDone: () => void; onSaved?: (title: string) => void; initial?: string }) {
  const t = useT(), q = useQueryClient(), { busy, run } = useAct(), [name, setName] = useState(initial ?? s.title), clean = name.trim();
  const save = () => void run(async () => {
    await runJob('/api/rename', { id: s.id, title: clean }, { timeoutMs: IDLE_MS });
    patchSession(q, s.id, { title: clean });
    onSaved?.(clean);
    toast.show({ text: t('rename.done') });
    onDone();
  });
  return (
    <form className="fd" onSubmit={e => { e.preventDefault(); if (clean && clean !== s.title) save(); else onDone(); }}>
      <input className="tf" type="text" autoFocus maxLength={200} value={name} onChange={e => setName(e.target.value)} aria-label={t('rename.label')} disabled={busy} />
      {busy && <p className="hint" role="status">{t('idle.waiting')}</p>}
      <div className="ac"><Button onClick={onDone}>{busy ? t('ui.close') : t('ui.cancel')}</Button><Button kind="primary" type="submit" busy={busy} disabled={!clean}>{t('rename.save')}</Button></div>
    </form>
  );
}
