import { useQuery } from '@tanstack/react-query';
import { extrasQuery } from '../../api/extras';
import type { SlimSession } from '../../api/types';
import { ago, limitResetTime } from '../../domain/format';
import { language } from '../../domain/prefs';
import { useT } from '../../i18n';
import { Fold } from '../../ui/fold';

/** Pages this session published, newest first, as Claude Desktop's artifacts pane lists them. */
export function ArtifactsSection({ s }: { s: SlimSession }) {
  const t = useT(), list = useQuery(extrasQuery(s.id)).data?.artifacts ?? [];
  if (!list.length) return null;
  return (
    <Fold label={t('artifacts.title')} summary={list.length.toLocaleString(language())}>
      <ul role="list" aria-label={t('artifacts.title')}>
        {[...list].reverse().map(a => <li key={a.url}><a className="ln" href={a.url} target="_blank" rel="noreferrer"><span className="grow"><b>{a.title || a.url}</b>{a.updatedAt > 0 && <small>{ago(a.updatedAt, t)}</small>}</span></a></li>)}
      </ul>
    </Fold>
  );
}

/** Prompts this session runs on a schedule (/loop and cron), and when each runs next. */
export function LoopsSection({ s }: { s: SlimSession }) {
  const t = useT(), list = useQuery(extrasQuery(s.id)).data?.loops ?? [];
  if (!list.length) return null;
  return (
    <Fold label={t('loops.title')} summary={list.length.toLocaleString(language())}>
      <ul role="list" aria-label={t('loops.title')}>
        {list.map(l => <li key={l.id}><div className="ln"><span className="grow"><b className="one">{l.prompt || l.cron}</b>
          <small>{[l.schedule || l.cron, l.recurring ? null : t('loops.once'), l.nextRunAt > Date.now() ? t('loops.next', { at: limitResetTime(l.nextRunAt, language()) }) : null].filter(Boolean).join(' · ')}</small></span></div></li>)}
      </ul>
    </Fold>
  );
}
