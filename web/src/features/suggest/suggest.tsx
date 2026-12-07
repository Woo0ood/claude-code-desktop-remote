import { useQuery } from '@tanstack/react-query';
import { useLayoutEffect, useState } from 'react';
import { call } from '../../api/http';
import type { SlimSession } from '../../api/types';
import { drafts } from '../../domain/drafts';
import { useT } from '../../i18n';
import { Icon } from '../../ui/icon';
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

/** On a phone: the suggestion floats over the box while the box is empty. A tap puts it in the box; nothing is sent. */
export function SuggestionChip({ id, text, onPick }: { id: string; text: string; onPick: (text: string) => void }) {
  const t = useT(), [draft, setDraft] = useState(() => drafts.get(id));
  useLayoutEffect(() => { setDraft(drafts.get(id)); return drafts.subscribe(id, setDraft); }, [id]);
  if (draft.trim()) return null;
  return <button type="button" className="sug1" aria-label={t('suggest.label', { text })} onClick={() => onPick(text)}><Icon name="pen" small /><span className="one">{text}</span></button>;
}
