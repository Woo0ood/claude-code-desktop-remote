import { useContext, useEffect, useState, useSyncExternalStore } from 'react';
import { useLocation } from 'react-router';
import { useSessions } from '../../api/sessions';
import { streamState } from '../../api/stream';
import { drafts } from '../../domain/drafts';
import { useVersion } from '../../domain/version';
import { CLIBackend, useT } from '../../i18n';
import { leave } from '../../ui/leave';
import { useWide } from '../../ui/wide';

const online = { sub: (f: () => void) => { window.addEventListener('online', f); window.addEventListener('offline', f); return () => { window.removeEventListener('online', f); window.removeEventListener('offline', f); }; }, get: () => navigator.onLine !== false };

/** Above the list; on a phone, where only one of them is on screen, above the session while one is open. */
export function Banner({ inSession = false }: { inSession?: boolean }) {
  const wide = useWide(), home = useLocation().pathname === '/';
  return inSession === (!wide && !home) ? <Notice /> : null;
}
let since = 0;   // moving to another page does not start the wait again
/** The one thing standing in the way right now, most important first. */
function Notice() {
  const cli = useContext(CLIBackend);
  const t = useT(), on = useSyncExternalStore(online.sub, online.get), down = streamState(s => s.status !== 'open'), list = useSessions().data, [long, setLong] = useState(false), [help, setHelp] = useState(false), { next } = useVersion();
  useEffect(() => { if (!down) { since = 0; setLong(false); return; } since ||= Date.now(); const i = setTimeout(() => setLong(true), Math.max(0, since + 4000 - Date.now())); return () => clearTimeout(i); }, [down]);
  const box = (text: string, extra?: React.ReactNode) => <div className="bn" role="status" aria-label={t('conn.label')}><span className="grow">{text}</span>{extra}</div>;
  if (!on && down) return box(t('conn.offline'));
  if (down && long) return box(t('conn.down'));
  if (list && !list.cdp) {
    const message = list.desktop?.state === 'restarting' ? t('error.DESKTOP_RESTARTING') : t('conn.claude');
    if (cli) return box(message);
    return <>{box(message, <button type="button" aria-expanded={help} onClick={() => setHelp(!help)}>{t('conn.how')}</button>)}{help && <p className="bn bh">{t('conn.steps')}</p>}</>;
  }
  if (next) return box(t('conn.update'), <button type="button" onClick={() => { drafts.flush(); leave.reload(); }}>{t('app.reload')}</button>);
  return null;
}
