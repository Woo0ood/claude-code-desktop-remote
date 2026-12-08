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

/** Claude Desktop's "Start this in its own session?" card. Claude's turn waits until one of its two buttons is pressed. */
export function OfferCard({ id, offer, onHere }: { id: string; offer: Offer; onHere: () => void }) {
  const t = useT(), live = useLive(), { busy, run } = useAct(), armed = useArmed(offer.taskId), [pressed, setPressed] = useState<'new' | 'here' | ''>('');
  const answer = (choice: 'new' | 'here') => () => {
    setPressed(choice);
    void run(async () => {
      await call('/api/ext/offer', { body: { id, taskId: offer.taskId, choice }, timeoutMs: 20000 });
      toast.show({ text: choice === 'new' ? t('offer.started') : t('offer.kept') });
      await live.refresh();
      if (choice === 'here') onHere();
    }, f => {
      if (f.code === 'CHANGED') void live.refresh();
      return false;
    });
  };
  const label = (choice: 'new' | 'here', text: string) => (busy && pressed === choice ? t('approve.busy') : text);
  return (
    <section className="ap" aria-label={t('offer.title')}>
      <h2>{t('offer.title')}</h2>
      <p>{t('offer.hint')}</p>
      {offer.title && <div className="cm say1">{offer.title}</div>}
      <div className="kb">
        <Button kind="primary" busy={busy} disabled={!armed} data-key-for="go" data-calm="1" onClick={answer('new')}>{label('new', t('offer.new'))}{!busy && <kbd aria-hidden="true">{shortcut({ primary: true, key: 'Enter' })}</kbd>}</Button>
        <Button busy={busy} disabled={!armed} onClick={answer('here')}>{label('here', t('offer.here'))}</Button>
      </div>
    </section>
  );
}
