// What the service worker does, kept apart from it so it can be tested.
import words from './i18n/notify.json';

type Approval = { verb?: string; tool?: string; server?: string; target?: string; plan?: boolean };
type Push = {
  kind?: string; title?: string; body?: string; id?: string | null; tag?: string; renotify?: boolean; requireInteraction?: boolean; silent?: boolean;
  detail?: string; session?: string; approval?: Approval; risk?: string | null;
} | null;
export type Lang = keyof typeof words;
type Words = (typeof words)[Lang];
const TEST = 'Test notification';
const fill = (text: string, values: Record<string, string>) => text.replace(/\{(\w+)\}/g, (all, key: string) => values[key] ?? all);

// "Allow Claude to run npm test?", as Claude Desktop asks it, in the reader's language.
function approvalLine(a: Approval, w: Words): string {
  const target = a.target ?? '';
  if (a.plan) return target ? fill(w.allowPlan, { target }) : w.leavePlan;
  if (a.verb) return fill(w.allowVerb, { verb: (w.verbs as Record<string, string>)[a.verb] ?? a.verb, target });
  if (a.tool) {
    const tool = a.server ? fill(w.connectorTool, { tool: a.tool, server: a.server }) : `“${a.tool}”`;
    return fill(target ? w.allowUseOn : w.allowUse, { tool, target });
  }
  return target ? fill(w.allowOn, { target }) : w.allow;
}

// The notice as Claude Desktop shows it: the session over what Claude wrote, or its stock words when it wrote
// nothing; for an approval, the project over the request and the session it is for.
export function notificationFor(p: Push, lang: Lang): { title: string; options: NotificationOptions & { renotify?: boolean; actions?: [] } } {
  const w = words[lang], kind = p?.kind ?? '';
  const test = !kind && p?.title === 'Claude Code Desktop Remote' && p.body === TEST;
  let body = p?.body ?? '';
  if (!p) body = w.update;
  else if (test) body = w.test;
  else if (kind === 'done' || kind === 'awaiting' || kind === 'question') body = p.detail || w[kind];
  else if (kind === 'approval' && p.approval) body = [approvalLine(p.approval, w), p.risk ? fill(w.risk, { risk: p.risk }) : '', p.session ?? ''].filter(Boolean).join('\n');
  const title = kind === 'device-paired' ? w.paired : p?.title || 'Claude Code Desktop Remote';
  return {
    title,
    // No Allow or Deny buttons: they would press whatever is on the computer's screen by then, unseen.
    options: { body, icon: '/icon-192.png', badge: '/badge-96.png', tag: p?.tag ?? 'ccdr', renotify: p?.renotify !== false, requireInteraction: !!p?.requireInteraction, silent: !!p?.silent, data: kind === 'device-paired' ? { home: true } : { id: p?.id ?? null } },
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
