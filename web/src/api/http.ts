import { ApiError, readFailure } from './errors';

function randomId(): string {   // crypto.randomUUID is missing on plain-HTTP pages
  const a = new Uint8Array(12);
  crypto.getRandomValues(a);
  return 'w' + Array.from(a, b => b.toString(16).padStart(2, '0')).join('');
}
/** One per tab. The server sends a job's result only to the stream opened with the same id. */
export const clientId = randomId();
export const newId = randomId;

const unpaired = new Set<() => void>();
export const onUnpaired = (fn: () => void): (() => void) => { unpaired.add(fn); return () => { unpaired.delete(fn); }; };

export async function call<R = Record<string, unknown>>(path: string, o: { method?: 'GET' | 'POST'; body?: unknown; raw?: Blob; headers?: Record<string, string>; timeoutMs?: number; signal?: AbortSignal } = {}): Promise<R> {
  const ctl = new AbortController();
  let late = false;
  // The limit covers the body too: a phone that sleeps mid-answer would otherwise leave the call pending for good.
  const timer = setTimeout(() => { late = true; ctl.abort(); }, o.timeoutMs ?? 15000);
  const abort = () => ctl.abort();
  o.signal?.addEventListener('abort', abort);
  try {
    const res = await fetch(path, {
      method: o.method ?? (o.body !== undefined || o.raw ? 'POST' : 'GET'), signal: ctl.signal, credentials: 'same-origin', cache: 'no-store',
      headers: { 'X-Baton-Client': clientId, ...(o.body !== undefined ? { 'Content-Type': 'application/json' } : {}), ...o.headers },
      body: o.raw ?? (o.body !== undefined ? JSON.stringify(o.body) : undefined),
    });
    const text = await res.text();
    let body: Record<string, unknown> | null = null;
    try { body = JSON.parse(text) as Record<string, unknown>; } catch { /* a proxy's error page */ }
    if (res.ok && body && body.ok !== false) return body as R;
    if (res.status === 401) unpaired.forEach(f => f());
    throw new ApiError(readFailure(res.status, body));
  } catch (e) {
    if (e instanceof ApiError || o.signal?.aborted) throw e;
    throw new ApiError({ kind: late ? 'timeout' : 'offline', code: null, detail: null });
  } finally { clearTimeout(timer); o.signal?.removeEventListener('abort', abort); }
}
