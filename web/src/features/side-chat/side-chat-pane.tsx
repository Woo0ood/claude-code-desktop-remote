import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { useOutgoing } from '../../api/outgoing';
import { useLive, useSessions } from '../../api/sessions';
import { useTranscript } from '../../api/transcript';
import { asking } from '../../domain/groups';
import { pendingView } from '../../domain/pending';
import { compactSettled } from '../../domain/compact';
import { ownSideChatMessages } from '../../domain/side-chat';
import { useT } from '../../i18n';
import { keepDock } from '../../ui/dock';
import { PageHead } from '../../ui/page';
import { useStop } from '../controls/stop';
import { ApprovalCard } from '../session/approval-card';
import { CompactingLine, PendingCompactPrompt } from '../session/compacting';
import { Composer } from '../session/composer';
import { DialogCard } from '../session/dialog-card';
import { Log } from '../session/log';
import { Replies } from '../session/message-actions';
import { OfferCard } from '../session/offer-card';
import { Pending } from '../session/outgoing';
import { QuestionCard } from '../session/question-card';
import { useQueue } from '../session/queue';
import { refreshUsage } from '../usage/queries';
import { sideChatQuote } from './side-chat';
import { RenameSideChat } from './rename';
import './side-chat-pane.css';

/** A side chat's own conversation, built like the session's conversation (header, log, glass composer dock)
 * but showing only the side chat's turns since it was forked off the main chat. */
export function SideChatPane({ id, header = false }: { id: string; header?: boolean }) {
  const t = useT(), log = useTranscript(id), lives = useLive(), q = useQueryClient();
  const listed = useSessions().data?.sessions.find(s => s.id === id);
  const session = listed ?? log.data?.meta ?? null;
  const live = lives.rows[id] ?? null;
  const [quote, setQuote] = useState<string | null>(() => sideChatQuote.peek(id));
  const [sent, setSent] = useState(0), input = useRef<HTMLTextAreaElement>(null);
  const dockRef = useCallback((el: HTMLDivElement | null) => keepDock(el), []);
  useEffect(() => { sideChatQuote.clear(id); }, [id]);
  const messages = log.data?.messages ?? [], own = ownSideChatMessages(messages, session?.createdAt);
  // An empty side chat is not listed; its first own turn makes it appear in the parent's list.
  const hadOwn = useRef(false), ownCount = own.messages.length;
  useEffect(() => {
    if (ownCount > 0 && !hadOwn.current && session?.parent?.id) void q.invalidateQueries({ queryKey: ['sidechats', session.parent.id] });
    hadOwn.current = ownCount > 0;
  }, [ownCount, session?.parent?.id, q]);
  const outgoing = useOutgoing(id), queue = useQueue(id);
  const pending = useMemo(() => pendingView(outgoing, queue, messages), [outgoing, queue, messages]);
  const settled = useMemo(() => compactSettled(own.messages), [own.messages]);
  const compacting = settled ? null : log.data?.compacting ?? (live?.phase === 'compacting' ? live.startedAt : null) ?? null;
  const wasCompacting = useRef(false);
  useEffect(() => {
    const was = wasCompacting.current;
    wasCompacting.current = compacting != null;
    if (!was || compacting != null) return;
    refreshUsage(id);
    const timers = [1500, 4000].map(ms => setTimeout(() => refreshUsage(id), ms));
    return () => timers.forEach(clearTimeout);
  }, [compacting, id]);
  const running = (!!session?.running || compacting != null) && !asking(live) && !settled;
  const stop = useStop(id);
  const state = running ? 'run' : live?.approval || live?.question || live?.dialog || live?.offer ? 'wait' : 'idle';
  const focusInput = () => setTimeout(() => input.current?.focus(), 0);
  const card = live && session
    ? live.question ? <QuestionCard key={live.question.id} id={id} question={live.question} />
      : live.approval ? <ApprovalCard key={live.approval.toolId} session={session} approval={live.approval} pcIdle={lives.pcIdle} onDenied={focusInput} />
        : live.offer ? <OfferCard key={live.offer.taskId} id={id} offer={live.offer} onHere={focusInput} />
          : live.dialog ? <DialogCard key={live.dialog.id} id={id} dialog={live.dialog} onStopped={focusInput} /> : null
    : null;
  // Older pages are still main chat rows until the fork boundary shows up in one of them.
  const hasMore = !!log.data?.hasMore && !own.cut;
  const title = session?.title && session.title !== t('new.title') && session.title !== '(untitled)' ? session.title : t('sidechat.action');
  const parent = session?.parentTitle === '(untitled)' ? t('new.title') : session?.parentTitle;
  const sub = session?.parent ? t('lineage.sideChatOf', { title: parent ?? t('lineage.unknownParent') }) : undefined;
  return <>
    {header && <PageHead title={title} sub={sub} showSide={false}>{session && <RenameSideChat s={session} />}</PageHead>}
    {log.isPending ? <div className="empty" role="status">{t('log.loading')}</div>
      : log.isError && !log.data ? <div className="empty" role="alert">{t('sidechat.loadFailed')}</div>
        : <Replies.Provider value={{ quote: setQuote, done: !running }}>
          <Log id={id} state={state} jump={sent} messages={own.messages} hasMore={hasMore} loadingOlder={log.loadingOlder} onOlder={() => void log.loadOlder()} sending={pending.length > 0}>
            <Pending id={id} entries={pending} />
            {compacting != null && <PendingCompactPrompt />}
            {compacting != null && <CompactingLine since={compacting} />}
          </Log>
        </Replies.Provider>}
    <div className="dk" ref={dockRef}>
      {card ?? <Composer id={id} session={session} running={running} compacting={compacting != null} stop={stop} quote={quote} onQuoteDone={() => setQuote(null)} onSent={() => setSent(n => n + 1)} inputRef={input} />}
    </div>
  </>;
}
