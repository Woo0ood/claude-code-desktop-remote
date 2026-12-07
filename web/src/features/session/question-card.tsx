import { Fragment, useState } from 'react';
import { call } from '../../api/http';
import { runJob } from '../../api/jobs';
import { useLive } from '../../api/sessions';
import type { PendingQuestion } from '../../api/types';
import { useT } from '../../i18n';
import { useAct } from '../../ui/act';
import { Button } from '../../ui/button';
import { Icon } from '../../ui/icon';
import { toast } from '../../ui/toast';
import { Markdown } from './markdown';

type Pick = { labels: string[]; other: string };

export function QuestionCard({ id, question }: { id: string; question: PendingQuestion }) {
  const t = useT(), live = useLive(), { busy, run } = useAct(), [picks, setPicks] = useState<Pick[]>(() => question.questions.map(() => ({ labels: [], other: '' })));
  const set = (i: number, p: Partial<Pick>) => setPicks(l => l.map((x, k) => (k === i ? { ...x, ...p } : x)));
  const answers = picks.map(p => ({ labels: p.labels, other: p.other.trim() })), ready = answers.every(a => a.labels.length || a.other);
  const send = () => void run(async () => {
    const r: { fallback?: string } = question.direct ? await call('/api/ext/answer', { body: { id, askId: question.id, answers } }) : await runJob<{ fallback?: string }>('/api/answer', { id, answers }, { timeoutMs: 90000 });
    toast.show({ text: r.fallback === 'message' ? t('ask.asMessage') : t('ask.sent') });
    await live.refresh();
  });
  return (
    <form className="ap" aria-label={t('ask.title')} onSubmit={e => { e.preventDefault(); if (ready) send(); }}>
      <div className="qs">{question.questions.map((q, i) => (
        <fieldset key={i} disabled={busy}><legend>{q.question}</legend><p>{q.multiSelect ? t('ask.many') : t('ask.one')}</p>
          {(q.options ?? []).map(o => { const on = picks[i]!.labels.includes(o.label); return (
            <Fragment key={o.label}><label className={on ? 'op on' : 'op'}>
              <input className="vh" type={q.multiSelect ? 'checkbox' : 'radio'} name={`q${i}`} checked={on} onChange={() => set(i, { labels: q.multiSelect ? (on ? picks[i]!.labels.filter(l => l !== o.label) : [...picks[i]!.labels, o.label]) : [o.label], ...(q.multiSelect ? {} : { other: '' }) })} />
              <span className={q.multiSelect ? 'ck q1' : 'ck'}><Icon name="ok" /></span><span className="grow"><b>{o.label}</b>{o.description && <small>{o.description}</small>}</span>
            </label>{on && o.preview && <div className="tx pv"><Markdown text={o.preview} /></div>}</Fragment>
          ); })}
          <input className="tf" type="text" value={picks[i]!.other} onChange={e => set(i, { other: e.target.value, ...(q.multiSelect || !e.target.value ? {} : { labels: [] }) })} placeholder={t('ask.own')} aria-label={t('ask.ownLabel')} />
        </fieldset>
      ))}</div>
      <div className="kb one1"><Button kind="primary" type="submit" data-key-for="go" busy={busy} disabled={!ready}>{busy ? t('approve.busy') : question.questions.length > 1 ? t('ask.sendAll') : t('ask.send')}</Button></div>
    </form>
  );
}
