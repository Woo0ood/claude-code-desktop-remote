import { local } from './local';

const PRE = 'ccdr.draft.', MAX = 50;
export const NEW_TASK_DRAFT_PREFIX = 'new:';
const pending = new Map<string, { text: string; timer: ReturnType<typeof setTimeout> }>();
const listeners = new Map<string, Set<(text: string) => void>>();
const changed = (id: string, text: string) => listeners.get(id)?.forEach(fn => fn(text));

function write(id: string, text: string): void {
  if (!text) return local.remove(PRE + id);
  local.set(PRE + id, { text, at: Date.now() });
  // Split drafts belong to live tabs and have their own cleanup.
  if (id.startsWith(NEW_TASK_DRAFT_PREFIX)) return;
  try {
    const keys = Object.keys(localStorage).filter(k => k.startsWith(PRE) && !k.startsWith(PRE + NEW_TASK_DRAFT_PREFIX));
    if (keys.length > MAX) keys.map(k => ({ k, at: local.get<{ at: number }>(k, { at: 0 }).at })).sort((a, b) => a.at - b.at).slice(0, keys.length - MAX).forEach(x => local.remove(x.k));
  } catch { /* storage is off */ }
}
/** What was typed but not sent, per session, on this device. */
export const drafts = {
  get: (id: string): string => pending.get(id)?.text ?? local.get<{ text: string }>(PRE + id, { text: '' }).text ?? '',
  subscribe(id: string, fn: (text: string) => void): () => void {
    const set = listeners.get(id) ?? new Set();
    listeners.set(id, set);
    set.add(fn);
    return () => { set.delete(fn); if (!set.size) listeners.delete(id); };
  },
  set(id: string, text: string): void {
    clearTimeout(pending.get(id)?.timer);
    pending.set(id, { text, timer: setTimeout(() => { pending.delete(id); write(id, text); }, 300) });
    changed(id, text);
  },
  clear(id: string): void { clearTimeout(pending.get(id)?.timer); pending.delete(id); local.remove(PRE + id); changed(id, ''); },
  keys(prefix: string): string[] {
    try {
      const keys = Array.from({ length: localStorage.length }, (_, index) => localStorage.key(index));
      return keys.flatMap(key => key?.startsWith(PRE + prefix) ? [key.slice(PRE.length)] : []);
    } catch { return []; }
  },
  /** Save now: the page is going away. */
  flush(): void { for (const [id, p] of pending) { clearTimeout(p.timer); write(id, p.text); } pending.clear(); },
};
