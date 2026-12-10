import { createContext, useContext, type ReactNode } from 'react';
import { language } from '../../domain/prefs';
import { useT } from '../../i18n';
import { IconButton } from '../../ui/button';
import { copyText } from '../../ui/copy';
import { Tip } from '../../ui/tip';
import { toast } from '../../ui/toast';
import { ReadAloud } from '../read-aloud/read-aloud';
import { HistoryButtons } from '../rewind/rewind';
import './message-actions.css';

/** What the session page lends replies: quoting one into the composer, and whether the latest reply has finished. */
export const Replies = createContext<{ quote: (text: string) => void; done: boolean } | null>(null);

const sameDay = (a: Date, b: Date) => a.toDateString() === b.toDateString();

/** The hour and minute today, the date as well on another day, and the year only when it is not this one. */
function MessageTime({ ts }: { ts: string }) {
  const at = new Date(ts);
  if (Number.isNaN(at.getTime())) return null;
  const now = new Date(), lang = language();
  const short = new Intl.DateTimeFormat(lang, sameDay(at, now) ? { hour: '2-digit', minute: '2-digit' }
    : { ...(at.getFullYear() === now.getFullYear() ? {} : { year: 'numeric' }), month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }).format(at);
  const full = new Intl.DateTimeFormat(lang, { dateStyle: 'full', timeStyle: 'medium' }).format(at);
  return <Tip label={full}><time className="ma-time" dateTime={at.toISOString()}>{short}</time></Tip>;
}

function Row({ side, children }: { side: 'user' | 'reply'; children: ReactNode }) {
  return <div className={'ma ' + side}>{children}</div>;
}

function useCopy() {
  const t = useT();
  return (text: string) => void copyText(text).then(ok => toast.show({ text: ok ? t('copy.done') : t('copy.failed'), ...(ok ? {} : { tone: 'error' as const }) }));
}

/** Under a prompt: when it was sent, then copy, go back to it and branch off from it. */
export function PromptActions({ text, ts, target }: { text: string; ts: string | null; target?: { uuid: string } | { at: string } }) {
  const t = useT(), copy = useCopy();
  return <Row side="user">
    {ts && <MessageTime ts={ts} />}
    <IconButton icon="copy" label={t('copy.label')} onClick={() => copy(text)} />
    {target && <HistoryButtons target={target} rewind />}
  </Row>;
}

/** At the end of a reply: copy, quote, read aloud and branch off from it, then when it was written. */
export function ReplyActions({ text, ts, uuid }: { text: string; ts: string | null; uuid?: string }) {
  const t = useT(), copy = useCopy(), replies = useContext(Replies);
  return <Row side="reply">
    <IconButton icon="copy" label={t('copy.label')} onClick={() => copy(text)} />
    {replies && <IconButton icon="reply" label={t('quote.label')} onClick={() => replies.quote(text)} />}
    <ReadAloud reply={text} />
    {uuid && <HistoryButtons target={{ uuid }} />}
    {ts && <MessageTime ts={ts} />}
  </Row>;
}
