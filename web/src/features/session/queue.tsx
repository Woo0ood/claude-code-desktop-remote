import { useQuery, useQueryClient } from '@tanstack/react-query';
import { call } from '../../api/http';
import { runJob } from '../../api/jobs';
import type { PcOutboxItem } from '../../api/types';
import { useT } from '../../i18n';
import { useAct } from '../../ui/act';
import { IconButton } from '../../ui/button';
import { attachmentName, splitAttachments } from '../attach/sent';

/** What the computer is holding for this session until the turn ends. */
export function useQueue(id: string): PcOutboxItem[] {
  const r = useQuery({ queryKey: ['pc-outbox'], queryFn: ({ signal }) => call<{ pending: PcOutboxItem[] }>('/api/outbox', { signal }), refetchInterval: q => (q.state.data?.pending.length ? 5000 : false) });
  return (r.data?.pending ?? []).filter(i => i.session === id && i.state === 'pending');
}
function Item({ i, id, running }: { i: PcOutboxItem; id: string; running: boolean }) {
  const t = useT(), q = useQueryClient(), { busy, run } = useAct();
  const act = (path: string) => () => void run(async () => { try { await runJob(path, { id, outboxId: i.id }); } finally { void q.invalidateQueries({ queryKey: ['pc-outbox'] }); } });
  const { text, paths } = splitAttachments(i.text);
  return (
    <li className="qd"><span className="one">{[text, ...paths.map(attachmentName)].filter(Boolean).join(' · ')}</span>
      {i.held && running ? <><button type="button" disabled={busy} onClick={act('/api/queued/send-now')}>{t('queue.now')}</button><IconButton icon="x" label={t('queue.remove')} disabled={busy} onClick={act('/api/queued/cancel')} /></>
        : <span className="dim qw">{running ? t('queue.later') : t('queue.handing')}</span>}
    </li>
  );
}
export function Queue({ id, items, running }: { id: string; items: PcOutboxItem[]; running: boolean }) {
  const t = useT();
  return items.length ? <ul aria-label={t('queue.title')}>{items.map(i => <Item key={i.id} i={i} id={id} running={running} />)}</ul> : null;
}
