import { useQuery } from '@tanstack/react-query';
import { useLayoutEffect, useState } from 'react';
import { call } from '../../api/http';
import type { SlimSession } from '../../api/types';
import { drafts } from '../../domain/drafts';
import { local } from '../../domain/local';
import { useT } from '../../i18n';
import { Icon } from '../../ui/icon';
import { useLinger } from '../../ui/linger';
import './suggest.css';

const SOON_MS = 60_000;   // Claude writes the suggestion a few seconds after a turn ends

/** The next step Claude suggests for a session that is not running, as Claude itself has it. */
export function useSuggestion(s: SlimSession | null): string | null {
  const idle = !!s && !s.running;
  const q = useQuery({
    queryKey: ['suggestion', s?.id, s?.turns ?? 0, s?.at ?? 0], enabled: idle, retry: false, staleTime: 20_000,
    queryFn: ({ signal }) => call<{ suggestion: string | null }>('/api/ext/suggestion?id=' + encodeURIComponent(s!.id), { signal }),
    refetchInterval: query => (!query.state.data?.suggestion && Date.now() - (s?.at ?? 0) < SOON_MS ? 5000 : false),
  });
  return idle ? q.data?.suggestion ?? null : null;
}

const HIDDEN = 'ccdr.suggest.hidden', KEEP = 50;
/** The suggestion each session's reader closed, so it stays closed until Claude suggests something else. */
const hidden = () => local.get<Record<string, string>>(HIDDEN, {});
function hide(id: string, text: string) {
  const all = Object.entries(hidden()).filter(([key]) => key !== id).slice(-(KEEP - 1));
  local.set(HIDDEN, Object.fromEntries([...all, [id, text]]));
}

/** On a phone: the suggestion floats over the box while the box is empty. A tap puts it in the box; nothing is sent.
 * It can sit over the last reply's actions, so it can be closed; a new suggestion shows again. */
export function SuggestionChip({ id, text, onPick }: { id: string; text: string; onPick: (text: string) => void }) {
  const t = useT(), [draft, setDraft] = useState(() => drafts.get(id)), [closed, setClosed] = useState(() => hidden()[id] === text);
  useLayoutEffect(() => { setDraft(drafts.get(id)); return drafts.subscribe(id, setDraft); }, [id]);
  useLayoutEffect(() => { setClosed(hidden()[id] === text); }, [id, text]);
  const [shown, leaving] = useLinger(draft.trim() || closed ? null : text, 160);
  if (shown === null) return null;
  return (
    <div className={leaving ? 'sug1 bye' : 'sug1'} inert={leaving || undefined}>
      <button type="button" className="sug1-pick" aria-label={t('suggest.label', { text: shown })} onClick={() => onPick(shown)}><Icon name="pen" small /><span className="one">{shown}</span></button>
      <button type="button" className="sug1-close" aria-label={t('suggest.hide')} onClick={() => { hide(id, text); setClosed(true); }}><Icon name="x" small /></button>
    </div>
  );
}
