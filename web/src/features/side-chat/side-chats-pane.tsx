import type { SlimSession } from '../../api/types';
import { named } from '../../api/sessions';
import { ago } from '../../domain/format';
import { useT } from '../../i18n';
import { Icon } from '../../ui/icon';
import { useOpenSideChat, useSideChats } from './side-chat';

/** The side chats a session has: its own pane and the controls list. */
export function SideChatsPane({ s }: { s: SlimSession; arg?: string }) {
  const t = useT(), list = useSideChats(s.id), open = useOpenSideChat(s.id);
  if (!list.length) return <div className="empty">{t('sidechat.none')}</div>;
  return <div className="gl">
    {list.map(c => <button key={c.id} type="button" className="ln" onClick={() => open(c.id)}>
      <Icon name="chat" />
      <span className="grow one">{named(c).title}</span>
      <small className="one">{c.running ? t('group.running') : ago(c.at, t)}</small>
      <Icon name="cv" small />
    </button>)}
  </div>;
}
