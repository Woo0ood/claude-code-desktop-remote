import { memo, type ReactNode } from 'react';
import { Link } from 'react-router';
import { ago } from '../../domain/format';
import { asking, needsYou, type Row } from '../../domain/groups';
import { useT } from '../../i18n';
import { Elapsed } from '../../ui/elapsed';
import { forward } from '../../ui/go';
import { Icon } from '../../ui/icon';
import { Spark } from '../../ui/spark';
import { stars } from '../../domain/stars';
import { useAsk } from '../controls/session-menu';
import { StopSquare } from '../controls/stop';
import { toolName } from '../session/log-blocks';
import { dragSession } from '../split/drag';

function Now({ s, here }: { s: Row; here?: boolean }) {
  const t = useT(), l = s.live;
  if (s.running && !asking(l)) return <>{l?.step ? <>{toolName(l.step.tool, t, true)} <span className="mono">{l.step.meta}</span></> : t('live.thinking')}{l?.startedAt ? <> · <Elapsed since={l.startedAt} /></> : null}</>;
  if (l?.approval?.kind === 'access') return <>{t('approve.access')} {l.approval.text}</>;
  if (l?.approval?.kind === 'plan') return <>{t('approve.plan')}</>;
  if (l?.approval) return <span className="mono">$ {l.approval.text.length > 200 ? l.approval.text.slice(0, 200) + '…' : l.approval.text}</span>;
  if (l?.question) return <>{l.question.questions[0]?.question}</>;
  if (s.awaiting || l?.onComputer) return <>{l?.onComputer ? t('onComputer.short') : l?.ask ?? t('live.waiting')}</>;
  return <>{!here && s.folder ? `${s.folder} · ` : ''}{ago(s.at, t)}{s.bgJobs ? ` · ${t('live.background', { n: s.bgJobs })}` : ''}</>;
}
/** What a row uncovers when it is pulled to the left. */
function Actions({ s, onDone }: { s: Row; onDone: () => void }) {
  const t = useT(), ask = useAsk();
  return <div className="swa"><button type="button" onClick={() => { stars.getState().toggle(s.id); onDone(); }}><Icon name="star" />{s.starred ? t('star.remove') : t('star.add')}</button>{!s.archived && <button type="button" onClick={() => { onDone(); ask(s.id, 'archive'); }}><Icon name="box" />{t('archive.title')}</button>}</div>;
}
export const SessionRow = memo(({ s, current, openElsewhere, onSplit, pulled, onPulled, inProject, depth, parentTitle, fold, children }: { s: Row; current: boolean; openElsewhere?: boolean; onSplit?: (id: string) => void; pulled?: boolean; onPulled?: () => void; inProject?: boolean; depth: number; parentTitle?: string; fold?: ReactNode; children?: ReactNode }) => {
  const t = useT(), needs = needsYou(s, s.live), running = s.running && !needs;
  const parent = s.parent && !depth ? t('lineage.from', { title: parentTitle === '(untitled)' ? t('new.title') : parentTitle ?? t('lineage.unknownParent') }) : null;
  const active = running || needs || s.live?.onComputer;
  return (
    <li className="ri" data-id={s.id} data-swipe={needs ? undefined : s.id} data-depth={depth || undefined} data-open={openElsewhere ? '' : undefined}>
      {pulled && onPulled && <Actions s={s} onDone={onPulled} />}
      <div className={current ? 'rw cur' : 'rw'}>
        {fold}
        <Link className="go1" to={`/s/${encodeURIComponent(s.id)}`} viewTransition
          onDragStart={onSplit ? e => dragSession(e, s.id) : undefined}
          onClick={onSplit ? e => {
            if (!e.altKey || e.detail === 0) return forward();
            e.preventDefault();
            onSplit(s.id);
          } : forward}
          aria-current={current ? 'page' : undefined}>
          {depth > 0 && <span className="fork-glyph"><Icon name="fork" small /></span>}
          <span className="m1"><b className="one">{s.title}</b>
            <span className={s.live?.approval ? 'l wrap' : 'l one'}>{parent && !active ? parent : <Now s={s} here={inProject} />}</span>
            {parent && active && <span className="l one">{parent}</span>}
          </span>
          {openElsewhere && <span className="split-row-marker"><span className="vh">{t('split.inOther')}</span></span>}
          {s.starred && <span className="st1" title={t('star.on')}><Icon name="star" small /></span>}{running ? <Spark /> : (needs || s.unread) && <span className={needs ? 'gi w' : 'gi u'} title={needs ? t('group.needs') : t('row.unread')}><i /></span>}{!running && <Icon name="cv" small />}
        </Link>
        {running && <StopSquare id={s.id} title={s.title} />}
      </div>
      {children}
    </li>
  );
});
