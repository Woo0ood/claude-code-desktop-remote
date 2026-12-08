import { useEffect, useId, useRef, useState, type KeyboardEvent } from 'react';
import { useQuery } from '@tanstack/react-query';
import { call } from '../../api/http';
import { useT } from '../../i18n';
import { Button } from '../../ui/button';
import './commands.css';

type Command = { name: string; description?: string; argumentHint?: string; builtin?: boolean };

/** Keep focus in the composer while its command suggestions are open. */
export function useCommandPicker(id: string, text: string, onPick: (text: string) => void) {
  const t = useT(), popup = useId(), current = useRef<HTMLButtonElement>(null);
  const [dismissed, setDismissed] = useState(false), [index, setIndex] = useState(0);
  const open = !dismissed && /^\/\S*$/.test(text);
  const query = useQuery<{ commands: Command[] }>({
    queryKey: ['commands', id], enabled: open, retry: false,
    staleTime: query => query.state.data?.commands.length ? 5 * 60_000 : 0,
    queryFn: ({ signal }) => call('/api/ext/commands?' + new URLSearchParams({ id }), { signal }),
  });
  const prefix = text.slice(1).toLowerCase();
  const matches = open ? (query.data?.commands ?? []).filter(c => c.name.toLowerCase().startsWith(prefix)) : [];
  const active = Math.min(index, matches.length - 1);
  const choice = matches[active], activeId = choice ? `${popup}-${active}` : undefined;
  useEffect(() => { current.current?.scrollIntoView?.({ block: 'nearest' }); }, [activeId]);

  const reset = () => { setDismissed(false); setIndex(0); };
  const pick = (c: Command) => { setIndex(0); onPick('/' + c.name + ' '); };
  const onKey = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (!open || e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return false;
    switch (e.key) {
      case 'Escape': setDismissed(true); return true;
      case 'ArrowDown': if (choice) setIndex((active + 1) % matches.length); return true;
      case 'ArrowUp': if (choice) setIndex((active + matches.length - 1) % matches.length); return true;
      case 'Enter': if (choice) pick(choice); return true;
      default: return false;
    }
  };

  const list = open && (
    <div className="command-picker">
      {matches.length ? (
        <ul id={popup} role="list" aria-label={t('cmd.list')}>
          {matches.map((c, i) => (
            <li key={i}>
              <button ref={i === active ? current : undefined} id={`${popup}-${i}`} type="button"
                className="ln" data-active={i === active} onMouseDown={e => e.preventDefault()} onClick={() => pick(c)}>
                <span className="grow">
                  <span className="one command-name"><span className="mono">/{c.name}</span>{c.argumentHint && <> {c.argumentHint}</>}</span>
                  {c.description && <small className="one" title={c.description}>{c.description}</small>}
                </span>
                {c.builtin !== undefined && <small>{t(c.builtin ? 'cmd.builtIn' : 'cmd.custom')}</small>}
              </button>
            </li>
          ))}
        </ul>
      ) : (
        <div id={popup} className="command-status">
          {query.isError ? <><span role="alert">{t('cmd.loadFailed')}</span><Button small onClick={() => void query.refetch()}>{t('ui.retry')}</Button></>
            : <span role="status">{t(query.isPending ? 'cmd.loading' : 'cmd.noMatch')}</span>}
        </div>
      )}
    </div>
  );
  return { list, reset, onKey, inputProps: { 'aria-controls': open ? popup : undefined, 'aria-activedescendant': activeId, 'aria-autocomplete': open ? 'list' as const : undefined } };
}
