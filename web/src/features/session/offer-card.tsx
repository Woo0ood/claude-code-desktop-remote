import { useState } from 'react';
import { call } from '../../api/http';
import { useLive } from '../../api/sessions';
import type { Offer } from '../../api/types';
import { useT } from '../../i18n';
import { useAct } from '../../ui/act';
import { useArmed } from '../../ui/armed';
import { Button } from '../../ui/button';
import { shortcut } from '../../ui/shortcut';
import { toast } from '../../ui/toast';

type Choice = 'new' | 'here' | 'mute';
const done = { new: 'offer.started', here: 'offer.kept', mute: 'offer.muted' } as const;

/** Claude Desktop's "Start this in its own session?" card. Claude's turn waits until it is answered. */
export function OfferCard({ id, offer, onHere }: { id: string; offer: Offer; onHere: () => void }) {
  const t = useT(), live = useLive(), { busy, run } = useAct(), armed = useArmed(offer.taskId), [pressed, setPressed] = useState<Choice | ''>('');
  const answer = (choice: Choice) => () => {
    setPressed(choice);
    void run(async () => {
      await call('/api/ext/offer', { body: { id, taskId: offer.taskId, choice }, timeoutMs: 20000 });
      toast.show({ text: t(done[choice]) });
      await live.refresh();
      if (choice !== 'new') onHere();
    }, f => {
      if (f.code === 'CHANGED') void live.refresh();
      return false;
    });
  };
  const label = (choice: Choice, text: string) => (busy && pressed === choice ? t('approve.busy') : text);
  return (
    <section className="ap" aria-label={t('offer.title')}>
      <h2>{t('offer.title')}</h2>
      <p>{t('offer.hint')}</p>
      {offer.title && <div className="cm say1">{offer.title}</div>}
      <div className="kb">
        <Button kind="primary" busy={busy} disabled={!armed} data-key-for="go" data-calm="1" onClick={answer('new')}>{label('new', t('offer.new'))}{!busy && <kbd aria-hidden="true">{shortcut({ primary: true, key: 'Enter' })}</kbd>}</Button>
        <Button busy={busy} disabled={!armed} data-key-for="stop" onClick={answer('here')}>{label('here', t('offer.here'))}{!busy && <kbd aria-hidden="true">Esc</kbd>}</Button>
      </div>
      <button type="button" className="rj" disabled={busy || !armed} onClick={answer('mute')}>{label('mute', t('offer.mute'))}</button>
    </section>
  );
}
