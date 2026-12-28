// Messages on their way to the computer. Each is stored before it is sent. Once the server says it reached Claude it
// is delivered, and it stays on screen until the conversation itself shows it, so a sent message never blinks out.
// A cmid deduplicates sends, and a manual retry names the failed job it replaces.
// The storage key and fields are compatible with previously saved outboxes.
import { asFailure } from '../api/errors';
import type { Message, SendResult } from '../api/types';

export type OutItem = {
  cmid: string; sid: string; text: string; atts: string[]; at: number; tries: number; next: number; error: string;
  state: 'new' | 'sending' | 'accepted' | 'waiting' | 'stuck' | 'delivered'; jobId?: string | null; acceptedAt?: number; pcFail?: number;
  delivered?: number; // when the server said it reached Claude
  held?: boolean;     // Claude was busy: it waits in the queue for the turn to end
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
  /** A message already given to Claude some other way (a new session's first prompt): shown until the conversation has it. */
  addDelivered(sid: string, text: string, atts?: string[]): void;
  retry(cmid: string, manual?: boolean): void; remove(cmid: string): void; wake(): void;
  /** The computer took a queued message back: it never reaches the conversation, so the local copy goes at once. */
  cancelled(pcId: string): void;
  onResult(r: SendResult): void; seen(sid: string, messages: Message[]): void;
  list(sid?: string): OutItem[]; subscribe(fn: () => void): () => void; dispose(): void;
}

const HARD_MS = 35000, ASK_AFTER_MS = 45000, MAX_REFUSED = 3;
/** A delivered message the conversation never showed (reworded by a hook, say) goes after this long. */
const DELIVERED_KEEP_MS = 10 * 60000;
/** With no earlier view of the conversation to compare with, a row this much older than the send can still be it. */
const CLOCK_SLACK_MS = 120000;
export const blockedByDialog = (error?: string | null): boolean => error?.includes('blocked-by-dialog') === true;
const permanentErrors = new Set([
  'BAD_CLIENT', 'BAD_CWD', 'BRIDGE_REJECTED', 'DESKTOP_INTERFACE_UNAVAILABLE', 'EMPTY_MESSAGE',
  'INVALID_ATTACHMENT', 'NO_SUCH_MESSAGE', 'NO_SUCH_SESSION', 'SESSION_ACTIVE_ELSEWHERE', 'TEXT_TOO_LONG',
]);
export const needsManualRetry = (i: OutItem): boolean => i.state === 'stuck' || (i.state === 'waiting' && permanentErrors.has(i.error));
const pause = (n: number, cap: number) => Math.min(cap, 3000 * 2 ** Math.max(0, n - 1));
const flat = (s: string | undefined) => String(s ?? '').replace(/\s+/g, ' ').trim();
/** The part that tells one message from another. Replies quote the same start, so there it is the end. */
export const needle = (s: string) => { const f = flat(s); return f.startsWith('>') ? f.slice(-60) : f.slice(0, 60); };
const stamp = (ts: string | null | undefined) => Date.parse(ts ?? '') || 0;
/** Something sent: its words, its files, and the time after which the conversation can show it. */
export type Sent = { text: string; atts: string[]; since: number };
/** Whether a conversation row is this message as Claude received it: files first, one per line, then the words. */
export function sameMessage(m: Message, sent: Sent): boolean {
  if (m.queued || (m.role !== 'user' && m.role !== 'peer') || stamp(m.ts) <= sent.since) return false;
  const w = needle(sent.text), paths = sent.atts;
  if (paths.length) {
    if (m.role !== 'user') return false;
    const lines = (m.text ?? '').split(/\r?\n/);
    return paths.every((path, n) => lines[n] === '@' + path) && (!w || flat(lines.slice(paths.length).join('\n')).includes(w));
  }
  return !!w && flat(m.text).includes(w);
}
const rowKey = (m: Message, n: number) => m.uuid ?? `${m.ts}|${n}`;
/** Pairs each sent message, oldest first, with the first conversation row that is it and no earlier one took. */
export function shownIn<T>(sent: T[], of: (t: T) => Sent | null, messages: Message[]): Set<T> {
  const taken = new Set<string>(), found = new Set<T>();
  for (const t of sent) {
    const s = of(t);
    if (!s) continue;
    const n = messages.findIndex((m, k) => !taken.has(rowKey(m, k)) && sameMessage(m, s));
    if (n >= 0) { taken.add(rowKey(messages[n]!, n)); found.add(t); }
  }
  return found;
}
/** What the conversation must show for this outbox item to be on screen there; null while it is not sent. */
export function sentOf(i: OutItem): Sent | null {
  if (i.state === 'new') return null;
  return { text: i.text, atts: i.atts ?? [], since: i.after !== undefined ? stamp(i.after) : i.at - CLOCK_SLACK_MS };
}
/** Items still on their way: a delivered one no longer holds back the next message of its session. */
const unsent = (i: OutItem) => i.state !== 'delivered';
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
    if (r.ok) delivered(i, r.jobId, r.held); else refused(i, r.error ?? 'refused', r.jobId);
    void flush();
  }
  /** Claude has it: keep it on screen until the conversation shows it. */
  function delivered(i: OutItem, jobId = i.jobId, held = false): void {
    patch(i.cmid, { state: 'delivered', delivered: Date.now(), jobId, held, error: '', next: 0, retryJobId: undefined });
  }
  /** Drop delivered messages the conversation now shows, and any left too long. */
  function tidy(sid?: string): void {
    load();
    const now = Date.now(), done = items.filter(i => i.state === 'delivered' && (!sid || i.sid === sid));
    const shownNow = sid ? shownIn(done, sentOf, shown.get(sid) ?? []) : new Set<OutItem>();
    const old = done.filter(i => shownNow.has(i) || now - (i.delivered ?? 0) > DELIVERED_KEEP_MS).map(i => i.cmid);
    if (!old.length) return;
    items = items.filter(i => !old.includes(i.cmid)); save();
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
        if (s.result?.ok) { delivered(i, s.result.jobId, s.result.held); return true; }
        i = { ...i, retryJobId: s.done ? s.result?.jobId ?? undefined : undefined };
        patch(i.cmid, { retryJobId: i.retryJobId });
      }
      const r = await within(d.post({ ...i, tries: i.tries + 1 }));
      if (gone) return false;
      if (r.already) { if (!r.result || r.result.ok) delivered(i, r.result?.jobId ?? r.jobId, r.result?.held); else refused(i, r.result.error ?? 'refused', r.result.jobId); return true; }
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
      if (s.known && s.done && s.result) { if (s.result.ok) delivered(i, s.result.jobId, s.result.held); else refused(i, s.result.error ?? 'refused', s.result.jobId); }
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
    tidy();
    load();
    // Only the tab holding the lock sends, so anything marked as being sent was left behind by one that closed.
    for (const i of items) if (i.state === 'sending' && !inFlight.has(i.cmid)) i.state = 'waiting';
    for (let guard = 0; guard < 200 && !gone; guard++) {
      load();
      const heads = new Map<string, OutItem>(); for (const i of items) if (unsent(i) && !heads.has(i.sid)) heads.set(i.sid, i);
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
    const heads = new Map<string, OutItem>(); for (const i of items) if (unsent(i) && !heads.has(i.sid)) heads.set(i.sid, i);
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
    addDelivered(sid, text, atts = []) {
      load();
      const now = Date.now();
      items.push({ cmid: newCmid(), sid, text, atts, at: now, state: 'delivered', delivered: now, tries: 1, next: 0, error: '', after: new Date(now - CLOCK_SLACK_MS).toISOString() });
      save();
    },
    remove(cmid) { drop(cmid); void flush(); },
    cancelled(pcId) {
      load();
      // The computer's outbox entry is "ob_" and the job that sent it: a taken-back message never shows in
      // the conversation, so waiting for it to (or for the delivered keep time) would leave a ghost bubble.
      const i = items.find(x => x.jobId && `ob_${x.jobId}` === pcId);
      if (i) drop(i.cmid);
    },
    wake() {
      load(); let n = 0;
      // Accepted, but the connection was gone since: its result may have been missed, or the server that took it ended.
      for (const i of items) if (i.state === 'waiting' && i.next) { i.next = 0; n++; } else if (i.state === 'accepted') { i.acceptedAt = 0; i.next = 0; n++; }
      if (n) save(); void flush();
    },
    onResult,
    seen(sid, messages) { shown.set(sid, messages); tidy(sid); },
    list: sid => (sid ? items.filter(i => i.sid === sid) : items.slice()),
    subscribe(fn) { subs.add(fn); return () => { subs.delete(fn); }; },
    dispose() { gone = true; clearTimeout(timer); off(); },
  };
}
