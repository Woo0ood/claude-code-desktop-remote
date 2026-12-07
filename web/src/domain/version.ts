import { useQuery } from '@tanstack/react-query';
import { useSessions } from '../api/sessions';

const NAME = /\/assets\/main-([\w-]+)\.js/;
/** The copy of the app this page is really running: it may have come from the phone, not from the computer. */
const running = (): string | null => NAME.exec([...document.querySelectorAll('script[src]')].map(s => s.getAttribute('src')).join(' '))?.[1] ?? null;
const latest = async (signal: AbortSignal): Promise<string | null> => NAME.exec(await (await fetch('/', { signal, cache: 'no-store', credentials: 'same-origin' })).text())?.[1] ?? null;

/** Asked when the app opens and whenever the computer has something new. */
export function useVersion(): { mine: string | null; next: string | null; known: boolean } {
  const build = useSessions().data?.build, mine = running(), r = useQuery({ queryKey: ['version', build], enabled: !!build && !!mine, staleTime: Infinity, queryFn: ({ signal }) => latest(signal) });
  return { mine, next: mine && r.data && r.data !== mine ? r.data : null, known: !!r.data };
}
