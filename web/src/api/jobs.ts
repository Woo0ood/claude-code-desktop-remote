// Many actions answer 202 and send their result later over the live stream, once, to this client only.
import { ApiError, readFailure } from './errors';
import { call } from './http';
import { onEvent, streamState } from './stream';
import type { UiResult } from './types';

const waiting = new Map<string, (r: UiResult) => void>(), early = new Map<string, UiResult>();
onEvent('uiresult', r => {
  const w = waiting.get(r.jobId);
  if (w) return w(r);
  early.set(r.jobId, r);   // it can overtake the answer to the request
  setTimeout(() => early.delete(r.jobId), 30000);
});

const streamOpen = () => new Promise<void>((ok, no) => {
  if (streamState.getState().status === 'open') return ok();
  const stop = streamState.subscribe(s => { if (s.status === 'open') { stop(); clearTimeout(t); ok(); } });
  const t = setTimeout(() => { stop(); no(new ApiError({ kind: 'offline', code: null, detail: null })); }, 10000);
});

/** Runs an action to its real end. Never repeated here: after a timeout it may still have happened. */
export async function runJob<R = UiResult>(path: string, body?: unknown, o: { timeoutMs?: number } = {}): Promise<R> {
  await streamOpen();
  const first = await call<{ jobId?: string }>(path, { body, timeoutMs: 25000 });
  const id = first.jobId;
  if (!id) return first as R;
  const r = early.get(id) ?? await new Promise<UiResult>((ok, no) => {
    const t = setTimeout(() => { waiting.delete(id); no(new ApiError({ kind: 'timeout', code: null, detail: null })); }, o.timeoutMs ?? 60000);
    waiting.set(id, x => { clearTimeout(t); waiting.delete(id); ok(x); });
  });
  early.delete(id);
  if (!r.ok) throw new ApiError(readFailure(200, r));
  return r as R;
}
