// The live connection. The browser's own reconnecting is not used: it gives up after some errors, and never notices a
// connection that died silently while the phone slept.
import { create } from 'zustand';
import { clientId } from './http';
import type { StreamEvents } from './types';

type Name = keyof StreamEvents;
const NAMES: Name[] = ['sessions', 'messages', 'sendresult', 'uiresult', 'outbox', 'alert', 'ping'];
const PAUSES = [1000, 2000, 4000, 8000, 15000], SILENCE_MS = 45000;

export const streamState = create<{ status: 'connecting' | 'open' | 'down' }>(() => ({ status: 'connecting' }));
const listeners = new Map<Name, Set<(d: never) => void>>(), reopen = new Set<() => void>();

let es: EventSource | null = null, watching: string | undefined, watchQuery = '', build = '', heard = 0, fails = 0, missed = false;
let retry: ReturnType<typeof setTimeout> | undefined, watchdog: ReturnType<typeof setInterval> | undefined;

export function onEvent<N extends Name>(name: N, fn: (d: StreamEvents[N]) => void): () => void {
  const set = listeners.get(name) ?? new Set(); listeners.set(name, set);
  set.add(fn as (d: never) => void);
  return () => { set.delete(fn as (d: never) => void); };
}
/** Runs when the connection is back after a break: what was missed has to be read again. */
export const onReopen = (fn: () => void): (() => void) => { reopen.add(fn); return () => { reopen.delete(fn); }; };
export const setBuild = (b: string): void => { build = b; };

function open(): void {
  clearTimeout(retry); es?.close();
  if (streamState.getState().status !== 'down') streamState.setState({ status: 'connecting' });
  const q = new URLSearchParams({ client: clientId, delta: '1', ...(watchQuery ? { watch: watchQuery } : {}), ...(build ? { build } : {}) });
  const mine = new EventSource('/api/stream?' + q.toString());
  es = mine; heard = Date.now();
  mine.onopen = () => {
    if (es !== mine) return;
    heard = Date.now(); fails = 0; streamState.setState({ status: 'open' });
    if (missed) { missed = false; reopen.forEach(f => f()); }   // also when the first try failed: nothing was read yet
  };
  mine.onerror = () => { if (es === mine) lost(); };
  for (const n of NAMES) mine.addEventListener(n, (e: MessageEvent<string>) => {
    if (es !== mine) return;
    heard = Date.now();
    let d: never; try { d = JSON.parse(e.data) as never; } catch { return; }
    listeners.get(n)?.forEach(f => f(d));
  });
}
function lost(): void {
  es?.close(); es = null; missed = true; streamState.setState({ status: 'down' });
  clearTimeout(retry);
  retry = setTimeout(open, PAUSES[Math.min(fails++, PAUSES.length - 1)]);
}
const now = () => { if (watching !== undefined && streamState.getState().status !== 'open') { fails = 0; open(); } };

export function connect(watch: readonly string[]): void {
  const watched = [...new Set(watch)].slice(0, 4);
  const key = [...watched].sort().join(',');
  watchQuery = watched.join(',');
  if (watching === key && (es || retry)) return;
  const first = watching === undefined;
  watching = key;
  if (first) {
    window.addEventListener('online', now);
    document.addEventListener('visibilitychange', () => { if (document.visibilityState !== 'visible') return; if (Date.now() - heard > SILENCE_MS) lost(); now(); });
  }
  watchdog ??= setInterval(() => { if (es && Date.now() - heard > SILENCE_MS) lost(); }, 5000);
  open();   // changing what is watched is not a break: nothing else was missed in between
}
