import { outbox } from '../../api/outgoing';
import type { NextBox as Box } from '../../api/types';
import { says } from '../../domain/next-box';
import { has, useT } from '../../i18n';
import { useArmed } from '../../ui/armed';
import { Button } from '../../ui/button';

/** Where things stand and what Claude needs to know. A button answers in your name, with the words on it. */
export function NextBox({ id, box, onSent }: { id: string; box: Box & { id: string }; onSent: () => void }) {
  const t = useT(), armed = useArmed(box.id), buttons = box.actions.map(a => ({ name: a.label || (a.action && has(`box.${a.action}`) ? t(`box.${a.action}` as never) : ''), text: says(a) })).filter(b => b.name && b.text);
  return (
    <section className="nx" aria-label={t('box.title')}>
      {box.recap && <p className="dim">{box.recap}</p>}<h2>{box.ask}</h2>
      {buttons.length > 0 && <div className="nxb">{buttons.map((b, i) => <Button key={b.name} kind={i ? 'plain' : 'primary'} disabled={!armed} onClick={() => { outbox.add(id, b.text!); onSent(); }}>{b.name}</Button>)}</div>}
    </section>
  );
}
