import { useState } from 'react';
import type { SlimSession } from '../../api/types';
import { named } from '../../api/sessions';
import { ago } from '../../domain/format';
import { useT } from '../../i18n';
import { Icon } from '../../ui/icon';
import { useOpenSideChat, useSideChats, useStartSideChat } from './side-chat';

/** One row: starts a new side chat on this session and opens it — no quote needed. */
export function NewSideChat({ s }: { s: SlimSession }) {
  const t = useT(), start = useStartSideChat(s.id), [busy, setBusy] = useState(false);
  const create = async () => { if (busy) return; setBusy(true); try { await start(''); } finally { setBusy(false); } };
  return <button type="button" className="ln" disabled={busy} aria-busy={busy || undefined} onClick={() => void create()}>
    <Icon name="plus" />
    <span className="grow">{busy ? t('sidechat.starting') : t('sidechat.new')}</span>
  </button>;
}

/** The side chats a session has: its own pane and the controls list. */
export function SideChatsPane({ s }: { s: SlimSession; arg?: string }) {
  const t = useT(), list = useSideChats(s.id), open = useOpenSideChat(s.id);
  return <>
    <div className="gl"><NewSideChat s={s} /></div>
    {list.length ? <div className="gl">
      {list.map(c => <button key={c.id} type="button" className="ln" onClick={() => open(c.id)}>
        <Icon name="chat" />
        <span className="grow one">{named(c).title}</span>
        <small className="one">{c.running ? t('group.running') : ago(c.at, t)}</small>
        <Icon name="cv" small />
      </button>)}
    </div> : <div className="empty">{t('sidechat.none')}</div>}
  </>;
}
