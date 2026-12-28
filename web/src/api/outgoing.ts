// The one outbox of this page, joined to the server, the live stream and the other tabs.
import { useSyncExternalStore } from 'react';
import { createOutbox, type SendStatus } from '../domain/outbox';
import { tabLock } from '../domain/tab-lock';
import { call } from './http';
import { onEvent, streamState } from './stream';
import type { SendResult } from './types';

const KEY = 'ccdr.outbox.v1';
export const outbox = createOutbox({
  storage: {
    read: () => { try { return localStorage.getItem(KEY); } catch { return null; } },
    write: s => { try { localStorage.setItem(KEY, s); } catch { /* full: it still goes from memory while the page is open */ } },
    onChange: fn => { const f = (e: StorageEvent) => { if (e.key === KEY) fn(); }; window.addEventListener('storage', f); return () => window.removeEventListener('storage', f); },
  },
  post: it => call<{ jobId?: string; again?: boolean; already?: boolean; result?: SendResult | null }>('/api/send', { body: { id: it.sid, text: it.text, attachments: it.atts, cmid: it.cmid, retryJobId: it.retryJobId }, timeoutMs: 20000 }),
  status: cmid => call<SendStatus>('/api/send/status?cmid=' + encodeURIComponent(cmid), { timeoutMs: 12000 }),
  lock: tabLock('ccdr.outbox'),
});
onEvent('sendresult', r => outbox.onResult(r));
// A queued message taken back on the computer (from this device or another) never shows in the conversation.
onEvent('outbox', e => { for (const c of ((e as { cancelled?: { id: string }[] } | null)?.cancelled ?? [])) outbox.cancelled(c.id); });
streamState.subscribe((s, p) => { if (s.status === 'open' && p.status !== 'open') outbox.wake(); });
window.addEventListener('online', () => outbox.wake());
document.addEventListener('visibilitychange', () => { if (document.visibilityState === 'visible') outbox.wake(); });

let snap = outbox.list();
outbox.subscribe(() => { snap = outbox.list(); });
export const useOutgoing = (sid: string) => useSyncExternalStore(f => outbox.subscribe(f), () => snap).filter(i => i.sid === sid);
