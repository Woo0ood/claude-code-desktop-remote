import { createContext, memo, useContext, useMemo, useState, type ReactNode } from 'react';
import type { Message } from '../../api/types';
import { toBlocks, toolKind, type Block, type Step } from '../../domain/blocks';
import { language } from '../../domain/prefs';
import { stepsSummary, stepVerb } from '../../domain/steps-summary';
import { CLIBackend, useT, type T } from '../../i18n';
import { Collapse } from '../../ui/collapse';
import { Icon } from '../../ui/icon';
import { PromptActions, Replies, ReplyActions } from './message-actions';
import { Spark } from '../../ui/spark';
import { AttachedFiles, splitAttachments } from '../attach/sent';
import { useQuery } from '@tanstack/react-query';
import { extrasQuery } from '../../api/extras';
import { EaselCard } from './easel-card';
import { FindingsCard } from './findings-card';
import { Files, Page, Widget } from './log-cards';
import { Markdown } from './markdown';
import { Pictures } from './pictures';
import { StepDetail } from './step-detail';

export const toolName = (tool: string, t: T, now = false) => { const k = toolKind(tool); return k ? t(now ? `tool.${k}.now` : `tool.${k}`) : tool.replace(/^mcp__/, '').replace(/__/g, ' · '); };

/** What the session is doing: a call without a result yet is running, held for approval, or was cut short. */
export type LogState = 'run' | 'wait' | 'idle';
const State = createContext<LogState>('run'), Session = createContext('');
const WidgetPrompt = createContext<((text: string) => void) | undefined>(undefined);

/** Delivered or read, for a message sent to another session, as Claude Desktop shows it. */
function Receipt({ tool }: { tool: string }) {
  const t = useT(), id = useContext(Session), r = useQuery({ ...extrasQuery(id), enabled: !!id, staleTime: 10000 }).data?.receipts?.find(x => x.toolUseId === tool);
  if (!r) return null;
  return <span className="dim">{r.readAt ? t('receipt.read') : r.delivery === 'delivered' ? t('receipt.delivered') : t('receipt.sent')}</span>;
}
const sendsToSession = /(^|__)ccd_session_mgmt__send_message$|^SendMessage$/;

function StepRow({ s }: { s: Step }) {
  const t = useT(), [open, setOpen] = useState(false), id = useContext(Session), state = useContext(State), now = !s.done && !s.stopped && state === 'run';
  const label = s.done && !toolKind(s.tool) ? stepVerb(s, t) ?? toolName(s.tool, t) : toolName(s.tool, t, now);
  const line = <>{now ? <Spark /> : <i />}<b>{s.done || now ? label : state === 'wait' ? t('live.waiting') : t('log.unfinished')}</b><span className="mono one">{s.meta}</span>{s.error ? <span className="dim">{t('log.failed')}</span> : s.done && s.id && sendsToSession.test(s.tool) && <Receipt tool={s.id} />}</>;
  if (!s.output && !(s.id && id)) return <div className={s.done || now ? 'st' : 'st no'}>{line}</div>;
  return (
    <>
      <button type="button" className={s.error ? 'st bad' : s.done || now ? 'st' : 'st no'} aria-expanded={open} onClick={() => setOpen(!open)}>{line}</button>
      <Collapse open={open}>{s.id && id ? <StepDetail id={id} tool={s.id} /> : <pre className="so" tabIndex={0} aria-label={t('log.output')}>{s.output}</pre>}</Collapse>
    </>
  );
}
function StepGroup({ b }: { b: Extract<Block, { k: 'steps' }> }) {
  const t = useT(), [open, setOpen] = useState(false), state = useContext(State);
  if (!b.collapsed) return <>{b.steps.map(s => <StepRow key={s.key} s={s} />)}</>;
  const running = state === 'run' && b.steps.some(s => !s.done);
  return (
    <>
      <button type="button" className={open ? 'st mr op' : 'st mr'} aria-expanded={open} onClick={() => setOpen(!open)}>{running ? <Spark /> : <Icon name="cv" />}{stepsSummary(b.steps, t, language())}</button>
      <Collapse open={open}>{b.steps.map(s => <StepRow key={s.key} s={s} />)}</Collapse>
    </>
  );
}
function Note({ b }: { b: Extract<Block, { k: 'note' }> }) {
  const t = useT(), title = b.kind === 'peer' && b.title ? t('log.note.peerNamed', { name: b.title }) : t(`log.note.${b.kind}`);
  if (b.kind === 'attachment') return <div className="nt">{title} <span className="mono">{b.text}</span></div>;
  if (b.kind === 'retry') return <div className="nt" role="status">{title}{': '}{b.text}</div>;
  return <Disclosure className="nt" label={title}><pre>{b.text}</pre></Disclosure>;
}
/** A line that opens what is under it, growing open and shrinking shut. */
function Disclosure({ className, label, children }: { className: string; label: ReactNode; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  return <div className={className}><button type="button" className="dsum" aria-expanded={open} onClick={() => setOpen(!open)}><Icon name="cv" />{label}</button><Collapse open={open}>{children}</Collapse></div>;
}
const One = memo(({ b }: { b: Block }) => {
  const t = useT(), id = useContext(Session), onWidgetPrompt = useContext(WidgetPrompt);
  switch (b.k) {
    case 'prompt': {
      const { paths, text } = splitAttachments(b.text);
      const bubble = <div className={b.queued ? 'pr h' : 'pr'}><div className={b.shell ? 'mono' : undefined}>{text}{b.queued && <span className="dim"> · {t('log.queued')}</span>}{b.pastes.map((p, i) => <Disclosure key={i} className="ps" label={t('log.pasted', { n: p.split('\n').length })}><pre tabIndex={0}>{p}</pre></Disclosure>)}{b.images && id && <Pictures id={id} of={b.images} />}{id && <AttachedFiles id={id} paths={paths} />}</div></div>;
      // Tapping a prompt on a touch screen focuses it, which shows its actions there the way hovering does elsewhere.
      return b.queued ? bubble : <div className="pm" tabIndex={-1}>{bubble}<PromptActions text={b.text} ts={b.ts} target={b.target} /></div>;
    }
    case 'text': return <div className="tx"><Markdown text={b.md} /></div>;
    case 'steps': return <StepGroup b={b} />;
    case 'note': return <Note b={b} />;
    case 'chapter': return <h2 className="chp">{b.title}</h2>;
    case 'files': return <Files b={b} id={id} />;
    case 'widget': return <Widget b={b} id={id} onPrompt={onWidgetPrompt} />;
    case 'page': return <Page b={b} id={id} />;
    case 'chart': return <EaselCard b={b} />;
    case 'findings': return <FindingsCard b={b} />;
    case 'answered': return b.dismissed ? <div className="nt">{t('log.dismissed')}</div> : <div className="pr"><div>{b.pairs.map(p => <div key={p.q}><span className="dim">{p.q}</span>{'\n'}{p.a}</div>)}</div></div>;
  }
}, (a, b) => a.b.key === b.b.key && JSON.stringify(a.b) === JSON.stringify(b.b));

type Reply = Extract<Block, { k: 'text' }>;
/** The last entry of each reply that has words, with the words it ends on. A reply ends where the next prompt starts;
 * the latest one only once it has finished. */
function replyEnds(blocks: Block[], lastDone: boolean): Map<string, Reply> {
  const ends = new Map<string, Reply>();
  let text: Reply | null = null, last: Block | null = null;
  for (const b of blocks) {
    if (b.k === 'prompt') {
      if (text && last) ends.set(last.key, text);
      text = last = null;
      continue;
    }
    if (b.k === 'text') text = b;
    last = b;
  }
  if (lastDone && text && last) ends.set(last.key, text);
  return ends;
}

export function Blocks({ messages, hide, state = 'run', id = '', onWidgetPrompt }: { state?: LogState; id?: string; messages: Message[]; hide?: (b: Block) => boolean; onWidgetPrompt?: (text: string) => void }) {
  const cliIdle = useContext(CLIBackend) && state === 'idle', replies = useContext(Replies);
  const all = useMemo(() => toBlocks(messages, cliIdle), [messages, cliIdle]);
  const blocks = all.filter(b => !hide?.(b)), ends = replies ? replyEnds(blocks, replies.done) : new Map<string, Reply>();
  return <Session.Provider value={id}><State.Provider value={state}><WidgetPrompt.Provider value={onWidgetPrompt}>{blocks.map(b => {
    const end = ends.get(b.key);
    return <div key={b.key} data-key={b.key} {...(end && { className: 'reply-end', tabIndex: -1 })}><One b={b} />{end && <ReplyActions text={end.md} ts={end.ts} uuid={end.uuid} />}</div>;
  })}</WidgetPrompt.Provider></State.Provider></Session.Provider>;
}
