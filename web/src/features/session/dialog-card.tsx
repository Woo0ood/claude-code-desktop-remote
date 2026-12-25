import { useState } from 'react';
import { call } from '../../api/http';
import { useModels } from '../../api/models';
import { useLive } from '../../api/sessions';
import type { Dialog } from '../../api/types';
import { modelLabel } from '../../domain/format';
import { useT } from '../../i18n';
import { useAct } from '../../ui/act';
import { useArmed } from '../../ui/armed';
import { Button } from '../../ui/button';
import { shortcut } from '../../ui/shortcut';
import { toast } from '../../ui/toast';

/** The two answers of each dialog, as Claude Desktop's buttons send them: go on first, stop second. */
const choices = { refusal: ['retry_fallback', 'edit_prompt'], autoMode: ['continue', 'interrupt'], trust: ['trust', 'decline'] } as const;

/** Claude Code's own questions that Claude Desktop answers inside the session. Claude waits until one is answered. */
export function DialogCard({ id, dialog: d, onStopped }: { id: string; dialog: Dialog; onStopped: () => void }) {
  const t = useT(), live = useLive(), { busy, run } = useAct(), armed = useArmed(d.id), [pressed, setPressed] = useState('');
  const { labels } = useModels();
  const vars: Record<string, string> = d.kind === 'refusal' ? { from: modelLabel(d.originalModel, labels) || 'Claude', to: modelLabel(d.fallbackModel, labels) || t('dialog.refusal.other') } : {};
  const [go, stop] = choices[d.kind];
  // Without auto mode's safety check, the safe answer is the one Enter presses.
  const [first, second] = d.kind === 'autoMode' ? [stop, go] : [go, stop];
  const answer = (choice: string) => () => {
    setPressed(choice);
    void run(async () => {
      await call('/api/ext/dialog', { body: { id, promptId: d.id, kind: d.kind, choice }, timeoutMs: 20000 });
      toast.show({ text: t(`dialog.${d.kind}.done.${choice}` as never, vars) });
      await live.refresh();
      if (choice === stop) onStopped();
    }, f => {
      if (f.code === 'CHANGED') void live.refresh();
      return false;
    });
  };
  const label = (choice: string) => (busy && pressed === choice ? t('approve.busy') : t(`dialog.${d.kind}.${choice}` as never, vars));
  return (
    <section className="ap" aria-label={t(`dialog.${d.kind}.title`)}>
      <h2>{d.kind === 'autoMode' && d.title ? d.title : t(`dialog.${d.kind}.title`)}</h2>
      {d.kind === 'refusal' && <p>{t('dialog.refusal.body', vars)}</p>}
      {d.kind === 'autoMode' && <>
        {d.paragraphs.length > 0 && <p style={{ whiteSpace: 'pre-line' }}>{d.paragraphs.join('\n\n')}</p>}
        {d.helpUrl && <p><a href={d.helpUrl} target="_blank" rel="noreferrer">{t('dialog.autoMode.more')}</a></p>}
      </>}
      {d.kind === 'trust' && <>
        <p>{t('dialog.trust.body')}</p>
        <div className="cm say1 mono">{d.directory}</div>
        {d.sources.length > 0 && <p className="hint">{t('dialog.trust.sources')} {d.sources.join(', ')}</p>}
      </>}
      <div className="kb">
        <Button kind="primary" busy={busy} disabled={!armed} data-key-for="go" data-calm="1" onClick={answer(first)}>{label(first)}{!busy && <kbd aria-hidden="true">{shortcut({ primary: true, key: 'Enter' })}</kbd>}</Button>
        <Button busy={busy} disabled={!armed} {...(second === stop ? { 'data-key-for': 'stop' } : {})} onClick={answer(second)}>{label(second)}{!busy && second === stop && <kbd aria-hidden="true">Esc</kbd>}</Button>
      </div>
    </section>
  );
}
