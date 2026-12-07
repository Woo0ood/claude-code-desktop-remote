import { useRef, type ReactNode } from 'react';
import { Link } from 'react-router';
import { useLive } from '../../api/sessions';
import { approvalView, decide } from '../../domain/approval';
import type { Row } from '../../domain/groups';
import { useT } from '../../i18n';
import { useAct } from '../../ui/act';
import { useArmed } from '../../ui/armed';
import { Button } from '../../ui/button';
import { forward, useGo } from '../../ui/go';
import { toast } from '../../ui/toast';

/** What can be answered without opening the session. */
export function Quick({ s }: { s: Row }): ReactNode {
  const t = useT(), live = useLive(), go = useGo(), { busy, run } = useAct(), pressed = useRef('');
  // Anything new that needs you moves the rows below it, perhaps just as a finger comes down.
  const armed = useArmed(Object.entries(live.rows).flatMap(([id, r]) => (r.approval ? [id + r.approval.toolId] : r.question ? [id + r.question.id] : [])).sort().join());
  const l = s.live, to = `/s/${encodeURIComponent(s.id)}`, open = (text: string) => <div className="qk"><Link className="bt" to={to} viewTransition onClick={forward}>{text}<span className="vh"> {s.title}</span></Link></div>;
  if (!l) return null;
  if (l.question) return open(t('ask.go'));
  const a = l.approval;
  if (!a) return null;
  const mode = approvalView(a, live.pcIdle, 'overview').mode;
  if (mode === 'pc-busy') return <><p className="hint qh">{t('approve.busyShort')}</p>{open(t('approve.look'))}</>;
  if (mode === 'open-first') return open(t('approve.look'));
  const answer = (kind: 'allow' | 'deny') => () => {
    pressed.current = kind;
    void run(async () => { await decide({ id: s.id, toolId: a.toolId, expect: a.text, kind }); toast.show({ text: kind === 'allow' ? t('approve.allowed') : t('approve.denied') }); await live.refresh(); },
      f => { void live.refresh(); if (f.code === 'MISMATCH' || f.code === 'AMBIGUOUS_CHOICE') { toast.show({ text: t('error.MISMATCH'), tone: 'error' }); go.to(to); return true; } return false; });
  };
  const name = (kind: string, text: string) => <>{busy && pressed.current === kind ? t('approve.busy') : text}<span className="vh"> {s.title}</span></>;
  return <div className="qk"><Button busy={busy} disabled={!armed} onClick={answer('deny')}>{name('deny', t('approve.deny'))}</Button><Button kind="primary" busy={busy} disabled={!armed} onClick={answer('allow')}>{name('allow', t('approve.once'))}</Button></div>;
}
