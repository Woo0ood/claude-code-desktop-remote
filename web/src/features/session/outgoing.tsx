import { outbox, useOutgoing } from '../../api/outgoing';
import { blockedByDialog, type OutItem } from '../../domain/outbox';
import { has, useT, type T } from '../../i18n';
import { AttachedFiles } from '../attach/sent';
import { Blocker } from '../notify/blocker';

function words(i: OutItem, t: T): string {
  if (i.state === 'new' || i.state === 'sending') return t('out.sending');
  if (i.state === 'accepted') return t('out.accepted');
  const why = has(`error.${i.error}`) ? t(`error.${i.error}` as never) : t('error.refused');
  if (i.state === 'stuck') return t('out.stuck', { why });
  return ['offline', 'timeout', 'server', 'unpaired', ''].includes(i.error) ? t('out.waiting') : t('out.later', { why });
}

const failed = (i: OutItem) => i.state === 'waiting' || i.state === 'stuck';
const blocked = (i: OutItem) => failed(i) && blockedByDialog(i.error);

/** Messages of this session that Claude does not have yet. */
export function Outgoing({ id }: { id: string }) {
  const t = useT();
  return <>{useOutgoing(id).map(i => {
    const showDialog = blocked(i);
    return <div key={i.cmid}>
      <div className="pr h">{i.text && <div>{i.text}</div>}<AttachedFiles id={id} paths={i.atts ?? []} /></div>
      {showDialog && <Blocker onClosed={() => {
        const current = outbox.list(id).find(o => o.cmid === i.cmid);
        if (current && blocked(current)) outbox.retry(i.cmid);
      }} />}
      <div className="nt os" role={i.state === 'stuck' && !showDialog ? 'alert' : undefined}><span className="grow">{showDialog ? undefined : words(i, t)}</span>
        {failed(i) && <><button type="button" className="lk" onClick={() => outbox.retry(i.cmid)}>{t('ui.retry')}</button><button type="button" className="lk" onClick={() => outbox.remove(i.cmid)}>{t('out.delete')}</button></>}
      </div>
    </div>;
  })}</>;
}
