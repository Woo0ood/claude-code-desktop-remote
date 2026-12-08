import { useQuery, useQueryClient } from '@tanstack/react-query';
import { extrasQuery } from '../../api/extras';
import { call } from '../../api/http';
import type { Chip } from '../../api/types';
import { useT } from '../../i18n';
import { useAct } from '../../ui/act';
import { useArmed } from '../../ui/armed';
import { Button } from '../../ui/button';
import { useGo } from '../../ui/go';
import { toast } from '../../ui/toast';

/** Presses a button on one of Claude Desktop's session notices, then rereads the notices. */
function useNotice(id: string) {
  const q = useQueryClient(), act = useAct();
  const press = (action: 'dismiss' | 'retry' | 'import', done: string, taskId?: string) => void act.run(async () => {
    await call('/api/ext/notice', { body: { id, action, ...(taskId ? { taskId } : {}) }, timeoutMs: 25000 });
    toast.show({ text: done });
    void q.invalidateQueries({ queryKey: ['sessions'] }); void q.invalidateQueries({ queryKey: extrasQuery(id).queryKey });
  }, f => { if (f.code === 'CHANGED') void q.invalidateQueries({ queryKey: extrasQuery(id).queryKey }); return false; });
  return { busy: act.busy, press };
}

function Task({ id, c }: { id: string; c: Chip }) {
  const t = useT(), go = useGo(), q = useQueryClient(), { busy, run } = useAct(), armed = useArmed(c.id), notice = useNotice(id);
  const start = () => void run(async () => {
    const r = await call<{ startedSessionId?: string }>('/api/chip/start', { body: { sessionId: id, taskId: c.id }, timeoutMs: 40000 });
    void q.invalidateQueries({ queryKey: ['sessions'] }); void q.invalidateQueries({ queryKey: ['extras', id] }); if (r.startedSessionId) go.to(`/s/${encodeURIComponent(r.startedSessionId)}`);
  });
  return (
    <section className="nx" aria-label={t('chip.title', { title: c.title })}>
      <h2>{c.title}</h2>{c.about && <p className="dim">{c.about}</p>}<p className="hint">{c.fork ? t('chip.fork') : c.worktree ? t('chip.worktree') : t('chip.here')}</p>
      <div className="nxb">
        {!c.fork && <Button busy={busy} disabled={!armed || notice.busy} onClick={start}>{busy ? t('new.starting') : t('new.start')}</Button>}
        <Button busy={notice.busy} disabled={!armed || busy} onClick={() => notice.press('dismiss', t('chip.dismissed'), c.id)}>{t('chip.dismiss')}</Button>
      </div>
    </section>
  );
}

/** Claude Desktop's banners above the message box: a side session that never started, a CLI session not yet resumed here. */
function Banners({ id }: { id: string }) {
  const t = useT(), x = useQuery(extrasQuery(id)).data, notice = useNotice(id);
  if (!x?.retryStart && !x?.importUnconfirmed) return null;
  const retry = !!x.retryStart;
  return (
    <section className="nx" role="status">
      <h2>{retry ? t('notice.retry.title') : t('notice.import.title')}</h2>
      <p className="dim">{x.error || (retry ? t('notice.retry.body') : t('notice.import.body'))}</p>
      <div className="nxb"><Button kind="primary" busy={notice.busy} onClick={() => retry ? notice.press('retry', t('notice.retry.done')) : notice.press('import', t('notice.import.done'))}>{retry ? t('notice.retry.go') : t('notice.import.go')}</Button></div>
    </section>
  );
}

export const Chips = ({ id, chips }: { id: string; chips: Chip[] }) => <><Banners id={id} />{chips.map(c => <Task key={c.id} id={id} c={c} />)}</>;
