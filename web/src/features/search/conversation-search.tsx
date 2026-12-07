import { useQuery } from '@tanstack/react-query';
import { Fragment, useEffect, useState } from 'react';
import { Link } from 'react-router';
import { call } from '../../api/http';
import { ago } from '../../domain/format';
import { useT } from '../../i18n';
import { Button } from '../../ui/button';
import { forward } from '../../ui/go';
import './search.css';

type Hit = {
  id: string; title: string; cwd: string | null; folder: string | null; archived: boolean;
  hasParent?: boolean; parentTitle?: string; sideChat?: boolean;
  snippet: string; matches: [start: number, end: number][]; at: number;
};

function Snippet({ text, matches }: { text: string; matches: Hit['matches'] }) {
  let at = 0;
  const parts = matches.map(([start, end]) => {
    const before = text.slice(at, start);
    at = end;
    return <Fragment key={start}>{before}<mark>{text.slice(start, end)}</mark></Fragment>;
  });
  return <span className="search-snippet">{parts}{text.slice(at)}</span>;
}

export function ConversationSearch({ query, folder, archived, starred, current, showSideChats }: {
  query: string; folder: string; archived: boolean; starred: ReadonlySet<string> | null; current: string | null; showSideChats: boolean;
}) {
  const t = useT(), q = query.trim(), ready = [...q].length >= 2;
  const [debounced, setDebounced] = useState('');
  useEffect(() => {
    if (!ready) { setDebounced(''); return; }
    const timeout = setTimeout(() => setDebounced(q), 300);
    return () => clearTimeout(timeout);
  }, [q, ready]);
  const result = useQuery({
    queryKey: ['conversation-search', q, archived], enabled: ready && q === debounced,
    retry: false, refetchOnWindowFocus: false,
    queryFn: ({ signal }) => call<{ hits: Hit[] }>('/api/ext/search?' + new URLSearchParams({ q, archived: archived ? '1' : '0' }), { signal }),
  });
  if (!ready) return null;
  const hits = (result.data?.hits ?? []).filter(hit => hit.archived === archived && (showSideChats || !hit.sideChat) && (!folder || hit.cwd === folder) && (!starred || starred.has(hit.id)));

  return <section className="conversation-search" aria-label={t('search.title')}>
    <h2 className="gp">{t('search.title')}</h2>
    {q !== debounced || result.isPending ? <p className="hint search-state" role="status">{t('search.loading')}</p>
      : result.isError ? <div className="search-state"><p className="err" role="alert">{t('search.failed')}</p><Button small onClick={() => void result.refetch()}>{t('ui.retry')}</Button></div>
        : !hits.length ? <p className="hint search-state" role="status">{t('search.empty')}</p>
          : <ul role="list">{hits.map(hit => <li key={hit.id}>
              <Link className="search-hit" to={`/s/${encodeURIComponent(hit.id)}`} onClick={forward} viewTransition aria-current={current === hit.id ? 'page' : undefined}>
                <span className="search-hit-head"><b className="one">{hit.title}</b><time dateTime={new Date(hit.at).toISOString()}>{ago(hit.at, t)}</time></span>
                {hit.hasParent && <small className="one lineage-search-subtitle">{t('lineage.from', { title: hit.parentTitle === '(untitled)' ? t('new.title') : hit.parentTitle ?? t('lineage.unknownParent') })}</small>}
                {hit.snippet && <Snippet text={hit.snippet} matches={hit.matches} />}
              </Link>
            </li>)}</ul>}
  </section>;
}
