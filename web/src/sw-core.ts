// What the service worker does, kept apart from it so it can be tested.
import words from './i18n/notify.json';

type Push = { kind?: string; title?: string; body?: string; id?: string | null; tag?: string; renotify?: boolean; requireInteraction?: boolean } | null;
export type Lang = keyof typeof words;
const APPROVAL = /^Approval needed · /;
const TEST = 'Test notification';

export function notificationFor(p: Push, lang: Lang): { title: string; options: NotificationOptions & { renotify?: boolean; actions?: [] } } {
  const w = words[lang], kind = p?.kind ?? '', folder = (p?.body ?? '').split(' · ')[1];
  const test = !kind && p?.title === 'Claude Code Desktop Remote' && p.body === TEST;
  const body = !p ? w.update : test ? w.test
    : kind === 'awaiting' || kind === 'done' ? [w[kind], folder].filter(Boolean).join(' · ')
      : kind === 'approval' ? `${w.approval}\n${p.body ?? ''}` : p.body ?? '';
  return {
    title: (p?.title ?? '').replace(APPROVAL, '') || 'Claude Code Desktop Remote',
    // No Allow or Deny buttons: they would press whatever is on the computer's screen by then, unseen.
    options: { body, icon: '/icon-192.png', badge: '/badge-96.png', tag: p?.tag ?? 'ccdr', renotify: p?.renotify !== false, requireInteraction: !!p?.requireInteraction, data: kind === 'device-paired' ? { home: true } : { id: p?.id ?? null } },
  };
}
export async function openTarget(data: { id?: string | null; home?: boolean }, clients: Pick<Clients, 'matchAll' | 'openWindow'>): Promise<void> {
  const wins = await clients.matchAll({ type: 'window', includeUncontrolled: true }) as WindowClient[];
  const w = wins[0];
  if (data.home === true) {
    const home = await w?.navigate('/');
    if (home) await home.focus();
    else await clients.openWindow('/');
    return;
  }
  if (!w) { await clients.openWindow(data.id ? `/s/${encodeURIComponent(data.id)}` : '/'); return; }
  await w.focus();
  if (data.id) w.postMessage({ type: 'open-session', id: data.id });
}

// ---- The app itself, kept on the device, so it opens when the computer is off ----
export type Kind = 'page' | 'asset' | 'file';
type Asked = Pick<Request, 'method' | 'mode' | 'url'>;
type Store = Pick<Cache, 'match' | 'put' | 'delete' | 'keys'>;
export const STORE = 'ccdr-app';
const PATIENCE = 4000;

/** Which requests the worker answers. Null: it stays out of the way. */
export function kindOf(r: Asked, origin: string): Kind | null {
  const u = new URL(r.url);
  if (r.method !== 'GET' || u.origin !== origin) return null;
  if (r.mode === 'navigate') return /^\/($|s\/|new-task$|settings(\/|$))/.test(u.pathname) ? 'page' : null;
  return u.pathname.startsWith('/assets/') ? 'asset' : /^\/(boot\.js|icon\.svg|[\w-]+\.png|manifest\.webmanifest)$/.test(u.pathname) ? 'file' : null;
}
const parts = (html: string): string[] => [...html.matchAll(/["'](\/assets\/[^"']+)["']/g)].map(m => m[1]!);
/** Keep this page as the app, unless it is the older app or a sign-in page, and drop the files of earlier versions. */
export async function takeIn(r: Response, c: Store): Promise<string[]> {
  if (!r.ok) return [];
  const html = await r.text(), files = parts(html); if (!files.length) return [];
  await c.put('/', new Response(html, { headers: r.headers }));
  for (const k of await c.keys()) { const p = new URL(k.url).pathname; if (p.startsWith('/assets/') && !files.includes(p)) await c.delete(p); }
  return files;
}
export async function answer(r: Asked, kind: Kind, net: () => Promise<Response>, c: Store): Promise<Response> {
  const key = kind === 'page' ? '/' : new URL(r.url).pathname, kept = await c.match(key);
  if (kind === 'asset' && kept) return kept;
  const late = kept && new Promise<null>(ok => { setTimeout(() => ok(null), PATIENCE); });
  try {
    const now = await (late ? Promise.race([net(), late]) : net());
    if (kept && (!now || now.status >= 500)) return kept;   // off, asleep, or only the proxy in front of it answers
    if (now!.ok) void (kind === 'page' ? takeIn(now!.clone(), c) : c.put(key, now!.clone())).catch(() => {});
    return now!;
  } catch (e) { if (kept) return kept; throw e; }
}
