import { memo, type ReactNode } from 'react';
import { Link } from 'react-router';
import { ago } from '../../domain/format';
import { asking, needsYou, type Row } from '../../domain/groups';
import { useT } from '../../i18n';
import { Elapsed } from '../../ui/elapsed';
import { forward } from '../../ui/go';
import { Icon } from '../../ui/icon';
import { Spark } from '../../ui/spark';
import { Tip } from '../../ui/tip';
import { stars } from '../../domain/stars';
import { useAsk } from '../controls/session-menu';
import { StopSquare } from '../controls/stop';
import { toolName } from '../session/log-blocks';
import { dragSession } from '../split/drag';

function Now({ s, here }: { s: Row; here?: boolean }) {
  const t = useT(), l = s.live;
  if (l?.phase === 'compacting') return <>{t('live.compacting')}{l.startedAt ? <> · <Elapsed since={l.startedAt} /></> : null}</>;
  if (s.running && !asking(l)) return <>{l?.step ? <>{toolName(l.step.tool, t, true)} <span className="mono">{l.step.meta}</span></> : t('live.thinking')}{l?.startedAt ? <> · <Elapsed since={l.startedAt} /></> : null}</>;
  if (l?.approval?.kind === 'access') return <>{t('approve.access')} {l.approval.text}</>;
  if (l?.approval?.kind === 'plan') return <>{t('approve.plan')}</>;
  if (l?.approval) return <span className="mono">$ {l.approval.text.length > 200 ? l.approval.text.slice(0, 200) + '…' : l.approval.text}</span>;
  if (l?.question) return <>{l.question.questions[0]?.question}</>;
  if (l?.dialog) return <>{t(`dialog.${l.dialog.kind}.title`)}</>;
  if (l?.offer) return <>{t('offer.title')} {l.offer.title}</>;
  if (s.awaiting || l?.onComputer) return <>{l?.onComputer ? t('onComputer.short') : l?.ask ?? t('live.waiting')}</>;
  return <>{!here && s.folder ? `${s.folder} · ` : ''}{ago(s.at, t)}{s.bgJobs ? ` · ${t('live.background', { n: s.bgJobs })}` : ''}</>;
}
/** The switch that folds a session's forks away, drawn after its name on a computer. */
export type ForkFold = { expanded: boolean; label: string; attention: boolean; disabled: boolean; toggle: () => void };
/** Sits inside the row's link, so it keeps the click and the keys to itself. */
function FoldSwitch({ fold }: { fold: ForkFold }) {
  const t = useT();
  const act = (e: { preventDefault(): void; stopPropagation(): void }) => { e.preventDefault(); e.stopPropagation(); if (!fold.disabled) fold.toggle(); };
  return <Tip label={fold.label}><span role="button" tabIndex={fold.disabled ? -1 : 0} className="fork-toggle" aria-expanded={fold.expanded} aria-label={fold.label}
    aria-disabled={fold.disabled || undefined} draggable={false} onClick={act} onKeyDown={e => { if (e.key === 'Enter' || e.key === ' ') act(e); }}>
    <Icon name="cv" small />
    {fold.attention && <span className="group-attention" title={t('group.hiddenAttention')} />}
  </span></Tip>;
}
/** What a row uncovers when it is pulled to the left. */
function Actions({ s, onDone }: { s: Row; onDone: () => void }) {
  const t = useT(), ask = useAsk();
  return <div className="swa"><button type="button" onClick={() => { stars.getState().toggle(s.id); onDone(); }}><Icon name="star" />{s.starred ? t('star.remove') : t('star.add')}</button>{!s.archived && <button type="button" onClick={() => { onDone(); ask(s.id, 'archive'); }}><Icon name="box" />{t('archive.title')}</button>}</div>;
}
export const SessionRow = memo(({ s, current, openElsewhere, onSplit, pulled, onPulled, canIgnore, inProject, depth, parentTitle, fold, children }: { s: Row; current: boolean; openElsewhere?: boolean; onSplit?: (id: string) => void; pulled?: boolean; onPulled?: () => void; canIgnore?: boolean; inProject?: boolean; depth: number; parentTitle?: string; fold?: ForkFold; children?: ReactNode }) => {
  const t = useT(), needs = needsYou(s, s.live), running = s.running && !needs;
  const parent = s.parent && !depth ? t(s.sideChat ? 'lineage.sideChatOf' : 'lineage.from', { title: parentTitle === '(untitled)' ? t('new.title') : parentTitle ?? t('lineage.unknownParent') }) : null;
  const active = running || needs || s.live?.onComputer;
  return (
    <li className="ri" data-id={s.id} data-swipe={needs && !canIgnore ? undefined : s.id} data-noleft={needs ? '' : undefined} data-ignore={canIgnore ? '' : undefined}
      data-depth={depth || undefined} data-open={openElsewhere ? '' : undefined}>
      {canIgnore && <div className="swi" aria-hidden="true"><Icon name="mute" />{t('ignore.action')}</div>}
      {pulled && onPulled && <Actions s={s} onDone={onPulled} />}
      <div className={current ? 'rw cur' : 'rw'}>
        <Link className="go1" to={`/s/${encodeURIComponent(s.id)}`} viewTransition
          onDragStart={onSplit ? e => dragSession(e, s.id) : undefined}
          onClick={onSplit ? e => {
            if (!e.altKey || e.detail === 0) return forward();
            e.preventDefault();
            onSplit(s.id);
          } : forward}
          aria-current={current ? 'page' : undefined}>
          {depth > 0 && <span className="fork-glyph"><Icon name={s.sideChat ? 'chat' : 'fork'} small /></span>}
          <span className="m1"><span className="tl"><b className="one">{s.title}</b>{fold && <FoldSwitch fold={fold} />}</span>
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
