import { useQueryClient } from '@tanstack/react-query';
import { outbox } from '../../api/outgoing';
import { runJob } from '../../api/jobs';
import { blockedByDialog, needsManualRetry, type OutItem } from '../../domain/outbox';
import type { PendingEntry } from '../../domain/pending';
import { has, useT, type T } from '../../i18n';
import { useAct } from '../../ui/act';
import { IconButton } from '../../ui/button';
import { AttachedFiles } from '../attach/sent';
import { Blocker } from '../notify/blocker';

function problem(i: OutItem, t: T): string {
  const manual = needsManualRetry(i), key = `error.${i.error}`;
  const why = i.error === 'BAD_CWD' ? t('out.folderMissing') : has(key) ? t(key) : t(manual ? 'out.checkSession' : 'error.refused');
  if (manual) return t('out.stuck', { why });
  return ['offline', 'timeout', 'server', 'unpaired', ''].includes(i.error) ? t('out.waiting') : t('out.later', { why });
}

const failed = (i?: OutItem) => i?.state === 'waiting' || i?.state === 'stuck';
const blocked = (i?: OutItem) => failed(i) && blockedByDialog(i!.error);

/** Waiting in the computer's queue for the turn to end: it can go now or be taken back. */
function QueueActions({ id, outboxId }: { id: string; outboxId: string }) {
  const t = useT(), q = useQueryClient(), { busy, run } = useAct();
  const act = (path: string) => () => void run(async () => { try { await runJob(path, { id, outboxId }); } finally { void q.invalidateQueries({ queryKey: ['pc-outbox'] }); } });
  return <>
    <button type="button" className="lk" disabled={busy} onClick={act('/api/queued/send-now')}>{t('queue.now')}</button>
    <button type="button" className="lk" disabled={busy} onClick={act('/api/queued/cancel')}>{t('queue.remove')}</button>
  </>;
}

/** Claude was busy when it got this one: it waits for the turn to end. */
const queued = (e: PendingEntry) => !!e.pc?.held || !!e.out?.held;

function Status({ id, e }: { id: string; e: PendingEntry }) {
  const t = useT(), i = e.out;
  if (i && failed(i)) {
    const showDialog = blocked(i);
    return <>
      {showDialog && <Blocker onClosed={() => {
        const current = outbox.list(id).find(o => o.cmid === i.cmid);
        if (current && blocked(current)) outbox.retry(i.cmid, false);
      }} />}
      <div className="nt os" role={needsManualRetry(i) && !showDialog ? 'alert' : undefined}><span className="grow">{showDialog ? undefined : problem(i, t)}</span>
        <button type="button" className="lk" onClick={() => outbox.retry(i.cmid)}>{t('ui.retry')}</button><button type="button" className="lk" onClick={() => outbox.remove(i.cmid)}>{t('out.delete')}</button>
      </div>
    </>;
  }
  if (queued(e)) return <div className="nt os"><span className="grow">{t('queue.later')}</span>{e.pc?.held && <QueueActions id={id} outboxId={e.pc.id} />}</div>;
  // Most messages show in the conversation within a second or two: say nothing unless it takes longer.
  return <div className="nt os slow" role="status"><span className="grow">{t('out.sending')}</span></div>;
}

/** Messages of this session that the conversation does not show yet, where they will appear. */
export function Pending({ id, entries }: { id: string; entries: PendingEntry[] }) {
  const t = useT();
  return <>{entries.map(e => <div key={e.key} className="pend">
    {queued(e)
      ? <div className="pr h"><div>{e.text}<AttachedFiles id={id} paths={e.atts} /></div></div>
      // Laid out as the conversation will show it, menu button included, so nothing moves when it takes over.
      : <div className="pr rewind-prompt"><div>{e.text}<AttachedFiles id={id} paths={e.atts} /></div>
        <IconButton icon="more" label={t('rewind.menu')} disabled tabIndex={-1} aria-hidden="true" style={{ visibility: 'hidden' }} /></div>}
    <Status id={id} e={e} />
  </div>)}</>;
}
