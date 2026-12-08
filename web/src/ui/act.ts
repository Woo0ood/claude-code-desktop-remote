import { useRef, useState } from 'react';
import { asFailure, failureText, type Failure } from '../api/errors';
import { useT } from '../i18n';
import { toast } from './toast';

/** One action at a time, with its progress. A failure is said aloud unless the caller handles it. */
export function useAct() {
  const t = useT();
  const [busy, setBusy] = useState(false), now = useRef(false);
  const run = async (fn: () => Promise<void>, onFail?: (f: Failure) => boolean | void): Promise<void> => {
    if (now.current) return;
    now.current = true; setBusy(true);
    try { await fn(); } catch (e) { const f = asFailure(e); if (onFail?.(f) !== true) toast.show({ text: failureText(f, t), tone: 'error' }); } finally { now.current = false; setBusy(false); }
  };
  return { busy, run };
}
