// Messages on their way to the computer. Each is stored before it is sent and leaves only when the server says it
// reached Claude. A cmid deduplicates sends, and a manual retry names the failed job it replaces.
// The storage key and fields are compatible with previously saved outboxes.
import { asFailure } from '../api/errors';
import type { Message, SendResult } from '../api/types';

export type OutItem = {
  cmid: string; sid: string; text: string; atts: string[]; at: number; tries: number; next: number; error: string;
  state: 'new' | 'sending' | 'accepted' | 'waiting' | 'stuck'; jobId?: string | null; acceptedAt?: number; pcFail?: number;
  retryJobId?: string | null; // null means a manual retry needs to check which job failed
  after?: string;    // the newest entry the session showed when this was first sent, by the computer's clock
  twin?: boolean;    // the same words were sent from here just before, so seeing them proves nothing
};
export type SendStatus = { known: boolean; done?: boolean; running?: boolean; result?: SendResult | null };
type Deps = {
  storage: { read(): string | null; write(s: string): void; onChange(fn: () => void): () => void };
  post(it: OutItem): Promise<{ jobId?: string | null; again?: boolean; already?: boolean; result?: SendResult | null }>;
  status(cmid: string): Promise<SendStatus>;
  /** Runs fn if no other tab is sending; false when one is. */
  lock(fn: () => Promise<void>): Promise<boolean>;
};
export interface Outbox {
  add(sid: string, text: string, atts?: string[]): OutItem;
  retry(cmid: string, manual?: boolean): void; remove(cmid: string): void; wake(): void;
  onResult(r: SendResult): void; seen(sid: string, messages: Message[]): void;
  list(sid?: string): OutItem[]; subscribe(fn: () => void): () => void; dispose(): void;
}

const HARD_MS = 35000, ASK_AFTER_MS = 45000, MAX_REFUSED = 3;
export const blockedByDialog = (error?: string | null): boolean => error?.includes('blocked-by-dialog') === true;
const permanentErrors = new Set([
  'BAD_CLIENT', 'BAD_CWD', 'BRIDGE_REJECTED', 'DESKTOP_INTERFACE_UNAVAILABLE', 'EMPTY_MESSAGE',
  'INVALID_ATTACHMENT', 'NO_SUCH_MESSAGE', 'NO_SUCH_SESSION', 'SESSION_ACTIVE_ELSEWHERE', 'TEXT_TOO_LONG',
]);
export const needsManualRetry = (i: OutItem): boolean => i.state === 'stuck' || (i.state === 'waiting' && permanentErrors.has(i.error));
const pause = (n: number, cap: number) => Math.min(cap, 3000 * 2 ** Math.max(0, n - 1));
const flat = (s: string | undefined) => String(s ?? '').replace(/\s+/g, ' ').trim();
/** The part that tells one message from another. Replies quote the same start, so there it is the end. */
const needle = (s: string) => { const f = flat(s); return f.startsWith('>') ? f.slice(-60) : f.slice(0, 60); };
const newCmid = () => 'm' + Date.now().toString(36) + Math.random().toString(36).slice(2, 10);
const valid = (x: unknown): x is OutItem => { const i = x as OutItem; return !!i && typeof i.cmid === 'string' && typeof i.sid === 'string' && typeof i.text === 'string' && typeof i.state === 'string'; };

export function createOutbox(d: Deps): Outbox {
  let items: OutItem[] = [], running = false, gone = false, again = false, timer: ReturnType<typeof setTimeout> | undefined;
  const subs = new Set<() => void>(), shown = new Map<string, Message[]>(), inFlight = new Set<string>();

  let written: string | null = null;   // what we last meant to store: if it is not there, storage is full or off
  const load = () => {
    const now = d.storage.read();
    if (written !== null && now !== written && now === unsaved) return;
    let raw: unknown = []; try { raw = JSON.parse(now ?? '[]'); } catch { /* broken: start empty */ }
    items = Array.isArray(raw) ? raw.filter(valid) : [];
  };
  const notify = () => subs.forEach(f => f());
  let unsaved: string | null | undefined;
  const save = () => { const s = JSON.stringify(items), was = d.storage.read(); d.storage.write(s); written = s; unsaved = d.storage.read() === s ? undefined : was; notify(); };
  /** Change one item as it is on disk now, so another tab's changes are kept. */
  const patch = (cmid: string, p: Partial<OutItem>) => { load(); const i = items.find(x => x.cmid === cmid); if (i) { Object.assign(i, p); save(); } };
  const drop = (cmid: string) => { load(); const n = items.length; items = items.filter(x => x.cmid !== cmid); if (items.length !== n) save(); };
  const at = (ts: string | null | undefined) => Date.parse(ts ?? '') || 0, said = new Set<string>(), key = (sid: string, text: string) => `${sid}|${needle(text)}`;
  const newest = (sid: string) => { const l = shown.get(sid); return l && new Date(Math.max(0, ...l.map(m => at(m.ts)))).toISOString(); };
  const arrived = (i: OutItem) => {
    if (i.after === undefined) return false;
    const after = at(i.after), paths = i.atts ?? [];
    const w = needle(i.text);
    const rows = (shown.get(i.sid) ?? []).filter(m => !m.queued && at(m.ts) > after);
    if (paths.length) {
      return rows.some(m => {
        if (m.role !== 'user') return false;
        const lines = (m.text ?? '').split(/\r?\n/);
        return paths.every((path, n) => lines[n] === '@' + path) && (!w || flat(lines.slice(paths.length).join('\n')).includes(w));
      });
    }
    return !!w && !i.twin && rows.some(m => (m.role === 'user' || m.role === 'peer') && flat(m.text).includes(w));
  };

  function failed(i: OutItem, code: string, how: 'connection' | 'restarting' | 'refused'): void {
    const now = Date.now();
    if (permanentErrors.has(code)) {
      refused(i, code);
    } else if (how === 'refused') {
      const pcFail = (i.pcFail ?? 0) + 1;
      patch(i.cmid, { pcFail, error: code, state: pcFail >= MAX_REFUSED ? 'stuck' : 'waiting', next: now + pause(pcFail * 3, 60000) });
    } else patch(i.cmid, { error: code, state: 'waiting', next: now + (how === 'restarting' ? 10000 : pause(i.tries, 20000)) });
  }
  function refused(i: OutItem, code: string, jobId = i.jobId): void {
    patch(i.cmid, { error: code.split(':', 1)[0]!, state: 'stuck', next: 0, jobId, retryJobId: undefined });
  }
  function onResult(r: SendResult): void {
    load();
    const i = items.find(x => (r.cmid ? x.cmid === r.cmid : !!r.jobId && x.jobId === r.jobId));
    if (!i || i.retryJobId === null) return;
    if (r.jobId && (r.jobId === i.retryJobId || (i.retryJobId === undefined && i.jobId && r.jobId !== i.jobId))) return;
    if (r.ok) drop(i.cmid); else refused(i, r.error ?? 'refused', r.jobId);
    void flush();
  }
  const within = <V,>(p: Promise<V>) => { let t: ReturnType<typeof setTimeout>; return Promise.race([p, new Promise<never>((_, no) => { t = setTimeout(() => no(new Error('hung')), HARD_MS); })]).finally(() => clearTimeout(t)); };

  /** One try. False when the computer could not be reached at all. */
  async function send(i: OutItem): Promise<boolean> {
    if (i.pcFail && arrived(i)) { drop(i.cmid); return true; }
    const after = i.after ?? (i.tries ? undefined : newest(i.sid));
    patch(i.cmid, { state: 'sending', tries: i.tries + 1, ...(after === undefined ? {} : { after }) }); inFlight.add(i.cmid);
    try {
      if (i.retryJobId === null) {
        const s = await within(d.status(i.cmid));
        if (gone) return false;
        load();
        if (items.find(x => x.cmid === i.cmid)?.state !== 'sending') return true;
        if (s.result?.ok) { drop(i.cmid); return true; }
        i = { ...i, retryJobId: s.done ? s.result?.jobId ?? undefined : undefined };
        patch(i.cmid, { retryJobId: i.retryJobId });
      }
      const r = await within(d.post({ ...i, tries: i.tries + 1 }));
      if (gone) return false;
      if (r.already) { if (!r.result || r.result.ok) drop(i.cmid); else refused(i, r.result.error ?? 'refused', r.result.jobId); return true; }
      load();
      // A duplicate may have been admitted by the page we just reloaded.
      // Its result goes to that page's stream, so ask for it now.
      if (items.find(x => x.cmid === i.cmid)?.state === 'sending') {
        patch(i.cmid, { state: 'accepted', jobId: r.jobId ?? null, acceptedAt: r.again ? 0 : Date.now(), error: '', next: 0, retryJobId: undefined });
      }
      return true;
    } catch (e) {
      if (gone) return false;
      load();
      if (items.find(x => x.cmid === i.cmid)?.state !== 'sending') return true;
      const f = asFailure(e), hung = e instanceof Error && e.message === 'hung';
      const code = blockedByDialog(f.code) || blockedByDialog(f.detail) ? 'blocked-by-dialog' : f.code ?? f.kind;
      if (f.data?.failed === true) {
        refused(i, code, typeof f.data.jobId === 'string' ? f.data.jobId : undefined);
        return true;
      }
      const how = f.code === 'DESKTOP_RESTARTING' ? 'restarting' : hung || f.kind !== 'refused' ? 'connection' : 'refused';
      failed({ ...i, tries: i.tries + 1 }, hung ? 'timeout' : code, how);
      return how === 'refused';
    } finally { inFlight.delete(i.cmid); }
  }
  /** Accepted long ago and no result came: the stream may have been down. Ask, never resend blindly. */
  async function ask(i: OutItem): Promise<void> {
    if (arrived(i)) return drop(i.cmid);
    try {
      const s = await within(d.status(i.cmid));
      if (s.known && s.done && s.result) { if (s.result.ok) drop(i.cmid); else refused(i, s.result.error ?? 'refused', s.result.jobId); }
      else if (s.known && s.running) {
        const now = Date.now();
        const recovering = i.acceptedAt === 0 && now - i.at < ASK_AFTER_MS;
        patch(i.cmid, { next: now + (recovering ? 1000 : 15000) });
      }
      else if (arrived(i)) drop(i.cmid);
      else patch(i.cmid, { state: 'waiting', next: 0, jobId: undefined });
    } catch { patch(i.cmid, { next: Date.now() + 12000 }); }
  }
  async function work(): Promise<void> {
    load();
    // Only the tab holding the lock sends, so anything marked as being sent was left behind by one that closed.
    for (const i of items) if (i.state === 'sending' && !inFlight.has(i.cmid)) i.state = 'waiting';
    for (let guard = 0; guard < 200 && !gone; guard++) {
      load();
      const heads = new Map<string, OutItem>(); for (const i of items) if (!heads.has(i.sid)) heads.set(i.sid, i);
      const now = Date.now(), all = [...heads.values()].filter(i => !inFlight.has(i.cmid));
      const due = all.filter(i => ['new', 'waiting', 'sending'].includes(i.state) && !needsManualRetry(i) && now >= (i.next || 0));
      const old = all.filter(i => i.state === 'accepted' && now - (i.acceptedAt ?? 0) > ASK_AFTER_MS && now >= (i.next || 0));
      if (!due.length && !old.length) return;
      const reached = await Promise.all([...due.map(send), ...old.map(i => ask(i).then(() => true))]);
      if (!reached.some(Boolean)) return;
    }
  }
  async function flush(): Promise<void> {
    if (gone) return;
    if (running) { again = true; return; }
    running = true; let mine = false;
    try { mine = await d.lock(work); } finally { running = false; }
    if (gone) return;
    if (again) { again = false; void flush(); return; }
    schedule(mine);
  }
  function schedule(mine = true): void {
    clearTimeout(timer);
    load();
    const heads = new Map<string, OutItem>(); for (const i of items) if (!heads.has(i.sid)) heads.set(i.sid, i);
    const at = [...heads.values()].filter(i => !needsManualRetry(i)).map(i => (i.state === 'accepted' ? Math.max((i.acceptedAt ?? 0) + ASK_AFTER_MS + 1, i.next || 0) : i.next || 0));
    if (at.length) timer = setTimeout(() => void flush(), Math.max(mine ? 250 : 1500, Math.min(...at) - Date.now()));
  }

  const off = d.storage.onChange(() => { load(); notify(); schedule(false); });
  load(); if (items.length) setTimeout(() => void flush(), 0);
  return {
    add(sid, text, atts = []) {
      load();
      const twin = said.has(key(sid, text)) || items.some(x => x.sid === sid && needle(x.text) === needle(text)); said.add(key(sid, text));
      const i: OutItem = { cmid: newCmid(), sid, text, atts, at: Date.now(), state: 'new', tries: 0, next: 0, error: '', ...(twin ? { twin } : {}) };
      items.push(i); save(); void flush();
      return i;
    },
    retry(cmid, manual = true) {
      load();
      const i = items.find(x => x.cmid === cmid);
      if (!i || (i.state !== 'waiting' && i.state !== 'stuck')) return;
      patch(cmid, { state: 'waiting', next: 0, pcFail: 0, error: '', ...(manual ? { retryJobId: i.retryJobId ?? null } : {}) });
      void flush();
    },
    remove(cmid) { drop(cmid); void flush(); },
    wake() {
      load(); let n = 0;
      // Accepted, but the connection was gone since: its result may have been missed, or the server that took it ended.
      for (const i of items) if (i.state === 'waiting' && i.next) { i.next = 0; n++; } else if (i.state === 'accepted') { i.acceptedAt = 0; i.next = 0; n++; }
      if (n) save(); void flush();
    },
    onResult,
    seen(sid, messages) { shown.set(sid, messages); },
    list: sid => (sid ? items.filter(i => i.sid === sid) : items.slice()),
    subscribe(fn) { subs.add(fn); return () => { subs.delete(fn); }; },
    dispose() { gone = true; clearTimeout(timer); off(); },
  };
}
