import type { Message } from '../api/types';

/** A compaction Claude finished: its command row, summary and output reach the transcript together
 * when it ends. Until the next message comes, the session is idle — a session list still saying it
 * runs is a step behind. */
export function compactSettled(messages: readonly Message[]): boolean {
  const last = messages.at(-1);
  if (!last || last.role !== 'system' || !/<local-command-std(out|err)>/.test(last.text ?? '')) return false;
  return messages.slice(-6, -1).some(m => m.role === 'compact' || (m.role === 'system' && /<command-name>\s*\/compact\s*<\/command-name>/.test(m.text ?? '')));
}
