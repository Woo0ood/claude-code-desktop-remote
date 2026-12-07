import { runJob } from '../api/jobs';
import type { Approval } from '../api/types';

export type ApprovalView = { mode: 'press' | 'open-first' | 'pc-busy' };
const READABLE = 200;   // what fits in a list row without cutting the command off

/** Whether a command may be answered where it is shown. The list offers it only when all of it can be read there. */
export function approvalView(a: Approval, pcIdle: boolean, where: 'overview' | 'session'): ApprovalView {
  if (where === 'session') return { mode: 'press' };
  if (!pcIdle && !a.direct) return { mode: 'pc-busy' };
  return { mode: a.allow === false || a.kind === 'plan' || a.risk || a.truncated || a.openCalls > 1 || a.text.length > READABLE || a.text.includes('\n') ? 'open-first' : 'press' };
}
export type Choice = { id: string; toolId: string; expect: string; kind: 'allow' | 'deny'; raw?: string; rules?: string; reason?: string };
/** `expect` is the text on this screen; the computer presses nothing unless its own prompt is for the same thing. */
export const decide = (c: Choice) => runJob<{ chose: string | null }>('/api/ext/approve', c);
