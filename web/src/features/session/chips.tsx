import { useQueryClient } from '@tanstack/react-query';
import { call } from '../../api/http';
import type { Chip } from '../../api/types';
import { useT } from '../../i18n';
import { useAct } from '../../ui/act';
import { useArmed } from '../../ui/armed';
import { Button } from '../../ui/button';
import { useGo } from '../../ui/go';

function Task({ id, c }: { id: string; c: Chip }) {
  const t = useT(), go = useGo(), q = useQueryClient(), { busy, run } = useAct(), armed = useArmed(c.id);
  const start = () => void run(async () => {
    const r = await call<{ startedSessionId?: string }>('/api/chip/start', { body: { sessionId: id, taskId: c.id }, timeoutMs: 40000 });
    void q.invalidateQueries({ queryKey: ['sessions'] }); void q.invalidateQueries({ queryKey: ['extras', id] }); if (r.startedSessionId) go.to(`/s/${encodeURIComponent(r.startedSessionId)}`);
  });
  return (
    <section className="nx" aria-label={t('chip.title', { title: c.title })}>
      <h2>{c.title}</h2>{c.about && <p className="dim">{c.about}</p>}<p className="hint">{c.fork ? t('chip.fork') : c.worktree ? t('chip.worktree') : t('chip.here')}</p>
      {!c.fork && <div className="nxb"><Button busy={busy} disabled={!armed} onClick={start}>{busy ? t('new.starting') : t('new.start')}</Button></div>}
    </section>
  );
}
export const Chips = ({ id, chips }: { id: string; chips: Chip[] }) => <>{chips.map(c => <Task key={c.id} id={id} c={c} />)}</>;
