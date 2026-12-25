import { useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode, type Ref } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { Link } from 'react-router';
import { asFailure, failureText } from '../../api/errors';
import { call } from '../../api/http';
import { outbox, useOutgoing } from '../../api/outgoing';
import { named, patchSession, useLive, useSessions } from '../../api/sessions';
import { useTranscript } from '../../api/transcript';
import type { LiveRow, Message, SlimSession } from '../../api/types';
import type { Block } from '../../domain/blocks';
import { asking } from '../../domain/groups';
import { needle } from '../../domain/outbox';
import { nextBox } from '../../domain/next-box';
import { drafts } from '../../domain/drafts';
import { compactSettled } from '../../domain/compact';
import { tokens } from '../../domain/format';
import { language } from '../../domain/prefs';
import { CLIBackend, useT } from '../../i18n';
import { starting } from '../../domain/panel';
import { useCurrent } from '../../shell';
import { Button } from '../../ui/button';
import { keepDock, morph } from '../../ui/dock';
import { forward } from '../../ui/go';
import { PageHead } from '../../ui/page';
import { useWide } from '../../ui/wide';
import { SuggestionChip, useSuggestion } from '../suggest/suggest';
import { Elapsed } from '../../ui/elapsed';
import { Spark } from '../../ui/spark';
import { modeSubtitle } from '../commands/permission-mode';
import { useStop } from '../controls/stop';
import { closeSessionNotices } from '../notify/push';
import { useExtras } from '../../api/extras';
import { Chips } from './chips';
import { Banner } from '../connection/banner';
import { LimitResume } from '../usage/usage';
import { refreshUsage } from '../usage/queries';
import { PromptHistory } from '../rewind/rewind';
import { Replies } from './message-actions';
import { usePaneKey } from '../side/pane-key';
import { CellWidth, useCellWidth } from '../side/cell-width';
import { SidePane } from '../side/side-pane';
import { useCell } from '../split/cell';
import { DropOverlay } from '../split/drop-overlay';
import { Composer } from './composer';
import { CompactingLine, PendingCompactPrompt } from './compacting';
import { FileSheet } from './file-sheet';
import { Log } from './log';
import { SelectionActions } from './selection-actions';
import { sideChatQuote } from '../side-chat/side-chat';
import { SideChatPane } from '../side-chat/side-chat-pane';
import { RenameSideChat } from '../side-chat/rename';
import { FileLinkSessionContext } from './markdown';
import { NextBox } from './next-box';
import { toolName } from './log-blocks';
import { Pending } from './outgoing';
import { pendingTexts, pendingView } from '../../domain/pending';
import { PlanBar } from './plan-bar';
import { useQueue } from './queue';

function RunningLine({ live, action, compacting }: { live: LiveRow | null; action?: ReturnType<typeof useStop>; compacting?: number | null }) {
  const t = useT(), since = live?.startedAt, count = live?.outTokens;
  if (compacting != null) return <CompactingLine since={compacting} action={action} />;
  return (
    <div className="running-line">
      <Spark />
      <span className="running-step one">{live?.step ? <>{toolName(live.step.tool, t, true)} <span className="mono">{live.step.meta}</span></> : t('live.thinking')}</span>
      {(since != null || !!count) && <span className="running-metrics">
        {since != null && <Elapsed since={since} />}
        {since != null && !!count && ' · '}
        {!!count && <span className="num">{t('live.tokens', { n: count.toLocaleString(language()) })}</span>}
      </span>}
      {action && <button type="button" className="running-stop" onClick={action.stop} disabled={action.busy} aria-busy={action.busy || undefined}>{t('stop.label')}</button>}
    </div>
  );
}
/** Opening a finished session clears its dot here. Never while something waits for an answer: that would hide it. */
function useSeen(s: SlimSession | null, live: LiveRow | null, liveKnown: boolean) {
  const q = useQueryClient(), id = s?.id, open = !!(live?.approval || live?.question), due = !!s && !s.running && (s.unread || (s.awaiting && liveKnown)) && !open;
  useEffect(() => {
    if (!due || !id) return;
    const i = setTimeout(() => { if (!document.hidden) call(`/api/seen?id=${encodeURIComponent(id)}`).then(() => patchSession(q, id, { unread: false, awaiting: false })).catch(() => {}); }, 1500);
    return () => clearTimeout(i);
  }, [due, id, q]);
}
/** Looking at a session clears its notices on this device, as Claude Desktop does for the session in front. */
function useNoticesSeen(id: string, approvalOpen: boolean) {
  useEffect(() => {
    const clear = () => { if (!document.hidden) closeSessionNotices(id, approvalOpen); };
    clear();
    document.addEventListener('visibilitychange', clear);
    return () => document.removeEventListener('visibilitychange', clear);
  }, [id, approvalOpen]);
}
const NONE: Message[] = [];
export type DeckProps = { session: SlimSession; live: LiveRow; pcIdle: boolean; focusInput: () => void };

type SessionProps = { id: string; aside?: (s: SlimSession) => ReactNode; deck?: (p: DeckProps) => ReactNode; head?: (s: SlimSession) => ReactNode; tools?: (s: SlimSession) => ReactNode };

export type SessionPageProps = Omit<SessionProps, 'id'>;
type HeaderSlots = { headStart?: ReactNode; headEnd?: (title: string) => ReactNode; titleId?: string; showSide?: boolean };

function permission(meta: SlimSession | null, mode: SlimSession['permissionMode']): SlimSession | null {
  return meta && mode !== undefined ? { ...meta, permissionMode: mode } : meta;
}

function Session({ id, deck, head, tools, aside, single, mainRef, headStart, headEnd, titleId, showSide }: SessionProps & HeaderSlots & { single?: boolean; mainRef?: Ref<HTMLElement> }) {
  const cli = useContext(CLIBackend), cell = useCell(), focused = cell?.focused ?? true;
  const t = useT(), log = useTranscript(id), listed = useSessions().data?.sessions.find(s => s.id === id), lives = useLive(), live = lives.rows[id] ?? null;
  const meta = listed ?? (log.data?.meta ? named(log.data.meta) : null), queue = useQueue(id), [quote, setQuote] = useState<string | null>(() => sideChatQuote.peek(id)), input = useRef<HTMLTextAreaElement>(null), [sent, setSent] = useState(0);
  useEffect(() => { sideChatQuote.clear(id); }, [id]);
  const messages = log.data?.messages ?? NONE, outgoing = useOutgoing(id), going = outgoing.length, [answered, setAnswered] = useState('');
  const settled = useMemo(() => compactSettled(messages), [messages]);
  // While Claude compacts, /compact is only a queued command in the transcript; the command row and
  // summary arrive together when it ends.
  const compacting = settled ? null : log.data?.compacting ?? (live?.phase === 'compacting' ? live.startedAt : null) ?? null;
  const wasCompacting = useRef(false);
  useEffect(() => {
    const was = wasCompacting.current;
    wasCompacting.current = compacting != null;
    if (!was || compacting != null) return;
    refreshUsage(id);
    // The CLI can report the new total a moment after it writes the boundary.
    const timers = [1500, 4000].map(ms => setTimeout(() => refreshUsage(id), ms));
    return () => timers.forEach(clearTimeout);
  }, [compacting, id]);
  const pending = useMemo(() => pendingView(outgoing, queue, messages), [outgoing, queue, messages]);
  const lastUserAt = useMemo(() => messages.reduce((at, message) => {
    if (message.role !== 'user' || message.queued || !message.ts) return at;
    return Math.max(at, Date.parse(message.ts) || 0);
  }, 0), [messages]);
  const tail = messages.at(-1), extras = useExtras(id, !!meta?.running, `${messages.length}|${tail?.ts ?? ''}`);
  const s = permission(meta, extras.permissionMode);
  const processCrashed = (log.data?.meta ?? meta)?.processCrashed;
  const asked = useMemo(() => nextBox(messages), [messages]), box = asked && asked.id !== answered && !going && !s?.running && !asking(live) ? asked : null;
  const suggestion = useSuggestion(s ?? null), [spent, setSpent] = useState<string | null>(null), wide = useWide();
  const paneKey = usePaneKey(id), { width, measure } = useCellWidth();
  const stop = useStop(id), [hasComposerContent, setHasComposerContent] = useState(false);
  const onSent = () => { setSent(n => n + 1); if (asked) setAnswered(asked.id); setSpent(suggestion); };
  const onWidgetPrompt = useCallback((text: string) => {
    const current = drafts.get(id);
    drafts.set(id, current ? `${current}\n${text}` : text);
    input.current?.focus();
  }, [id]);
  useSeen(s, live, !!live && !asked);
  useNoticesSeen(id, !!live?.approval);
  const dock = useRef<HTMLDivElement>(null), tall = useRef(0), shape = live?.question?.id ?? live?.approval?.toolId ?? (s?.running ? 'run' : 'idle');
  const dockRef = useCallback((el: HTMLDivElement | null) => { dock.current = el; return keepDock(el); }, []);
  useLayoutEffect(() => { morph(dock.current, tall.current); }, [shape]);
  useEffect(() => { tall.current = dock.current?.offsetHeight ?? 0; });
  useEffect(() => { if (log.data) outbox.seen(id, log.data.messages); }, [id, log.data]);

  const coming = log.isError && !log.data && (starting.get(id) ?? 0) > Date.now();
  useEffect(() => { if (!coming) return; const i = setInterval(() => void log.refetch(), 1000); return () => clearInterval(i); }, [coming, log]);
  const wrap = (content: ReactNode, pane?: ReactNode) => {
    const body = wide ? <CellWidth.Provider value={width}><div className="session-layout" ref={measure}>
      <div className="conversation">{content}</div>
      {pane}
    </div></CellWidth.Provider> : content;
    return single ? <main id="main" className={wide ? 'session-main' : undefined} ref={mainRef}>{body}{wide && <DropOverlay target={{ id }} />}</main> : body;
  };
  const header = (title: string, sub?: string, actions?: ReactNode, subtitleLink?: ReactNode) =>
    <PageHead title={title || (titleId ? t('log.loading') : '')} sub={sub} subtitleLink={subtitleLink} leading={headStart} titleId={titleId} showSide={showSide}>
      {headEnd ? <>{actions}{headEnd(title)}</> : actions}
    </PageHead>;
  // A new session: its first prompt is shown where the conversation will be, while Claude starts it.
  if (coming) return wrap(pending.length
    ? <>{header(t('new.title'))}<Log id={id} state="run" messages={NONE} hasMore={false} loadingOlder={false} onOlder={() => {}} sending><Pending id={id} entries={pending} /></Log></>
    : <>{header(t('new.title'))}<div className="empty" role="status">{t('new.waiting')}</div></>);
  if (log.isError && !log.data) return wrap(<>{header(s?.title ?? t('list.title'))}<div className="empty"><p>{failureText(asFailure(log.error), t)}</p><Button small onClick={() => void log.refetch()}>{t('ui.retry')}</Button></div></>);
  // A side chat is its own light conversation: its turns and a composer, without the session page around it.
  if (s?.sideChat) {
    const title = s.title && s.title !== t('new.title') && s.title !== '(untitled)' ? s.title : t('sidechat.action');
    const from = s.parent && <Link className="one session-parent" to={`/s/${encodeURIComponent(s.parent.id)}`} onClick={forward} viewTransition>
      {t('lineage.sideChatOf', { title: s.parentTitle === '(untitled)' ? t('new.title') : s.parentTitle ?? t('lineage.unknownParent') })}
    </Link>;
    return wrap(<>
      {header(title, undefined, <RenameSideChat s={s} />, from)}
      <SideChatPane id={id} />
    </>);
  }
  const lastAt = messages.findLastIndex(m => m.role === 'assistant' && !!m.text?.trim()), last = messages[lastAt], running = (!!s?.running || compacting != null) && !asking(live) && !settled;
  // The reply's actions belong under the reply: not under a message sent since, before the session shows it running.
  const replyEnds = !!last && !pending.length && !messages.slice(lastAt + 1).some(m => m.role === 'user' && !m.queued && !!m.text?.trim());
  const logState = running ? 'run' : live?.approval || (cli && (s?.awaiting || s?.running || live?.question)) ? 'wait' : 'idle';
  const waiting = pendingTexts(pending);
  const hide = (b: Block) => b.k === 'prompt' && b.queued && waiting.has(needle(b.text));   // shown with what is still on its way
  const focusInput = () => setTimeout(() => {
    const field = input.current;
    // An approval can finish after the user has moved to another cell.
    if (field && (!cell || field.closest('.cell[aria-current]'))) field.focus();
  }, 0);
  const card = s && live && !running && deck?.({ session: s, live, pcIdle: lives.pcIdle, focusInput });
  const next = suggestion && suggestion !== spent && !card && !box && !going && !quote && !running ? suggestion : null;
  const sub = [s?.folder, live?.ctxTokens ? t('live.context', { n: tokens(live.ctxTokens, language()) }) : null, modeSubtitle(s?.permissionMode, t)].filter(Boolean).join(' · ');
  const parentTitle = s?.parentTitle === '(untitled)' ? t('new.title') : s?.parentTitle;
  const parentLink = s?.parent && <Link className="one session-parent" to={`/s/${encodeURIComponent(s.parent.id)}`} onClick={forward} viewTransition>
    {t(s.sideChat ? 'lineage.sideChatOf' : 'lineage.from', { title: parentTitle ?? t('lineage.unknownParent') })}
  </Link>;
  return (
    <PromptHistory id={id} running={!!s?.running || !!going || (live != null && live.phase !== 'waiting')} onRewind={() => { setQuote(null); setSent(n => n + 1); }}>
    {wrap(<>
      {header(s?.title ?? '', sub, s && head?.(s), parentLink)}
      <Banner inSession />
      {log.isPending ? <div className="empty" role="status">{t('log.loading')}</div> : (
        <Replies.Provider value={{ quote: setQuote, done: !running && !card && replyEnds }}>
        <Log id={id} state={logState} jump={sent} messages={messages} hasMore={!!log.data?.hasMore} loadingOlder={log.loadingOlder} onOlder={() => void log.loadOlder()} hide={hide} onWidgetPrompt={onWidgetPrompt} sending={pending.length > 0}>
          {box && <NextBox id={id} box={box} onSent={onSent} />}
          {!running && (replyEnds || !last) && <Chips id={id} chips={extras.chips} />}
          <Pending id={id} entries={pending} />
          {processCrashed && <div className="nt" role="status">{t('log.processCrashed')}</div>}
          {compacting != null && <PendingCompactPrompt />}
          {running && !live?.onComputer && <RunningLine live={live} compacting={compacting} action={!wide && hasComposerContent ? stop : undefined} />}
        </Log>
        </Replies.Provider>
      )}
      <div className="dk" ref={dockRef}>
        <LimitResume id={id} running={!!s?.running} lastUserAt={lastUserAt} />
        {card || <>
          {live?.onComputer && <p className="hint onc" role="status">{t('onComputer.long')}</p>}
          <PlanBar plan={extras.plan} />
          <Composer id={id} session={s} running={running} compacting={compacting != null} stop={stop} quote={quote} onQuoteDone={() => setQuote(null)} inputRef={input}
            tools={s && tools?.(s)} onSent={onSent} suggestion={wide ? next : null} onContentChange={!wide && running ? setHasComposerContent : undefined} />
        </>}
      </div>
      {!wide && next && <SuggestionChip id={id} text={next} onPick={v => { drafts.set(id, v); input.current?.focus(); }} />}
      <SelectionActions session={id} onQuote={setQuote} />
    </>, paneKey !== null && s && <SidePane s={s} paneKey={paneKey} />)}
    {!wide && focused && s && aside?.(s)}
    {!wide && focused && <FileSheet id={id} />}
    </PromptHistory>
  );
}

export function SessionView(p: Omit<SessionProps, 'aside'> & HeaderSlots) {
  return <FileLinkSessionContext.Provider value={p.id}><Session key={p.id} {...p} /></FileLinkSessionContext.Provider>;
}

export function SessionPage(p: SessionPageProps & { mainRef?: Ref<HTMLElement> }) {
  const id = useCurrent(), t = useT();
  return id ? <Session key={id} id={id} {...p} single /> : <main id="main" ref={p.mainRef}><div className="empty">{t('list.none')}</div></main>;
}
