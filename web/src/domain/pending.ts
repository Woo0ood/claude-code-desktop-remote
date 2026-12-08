// The messages of a session that the conversation does not show yet, in one list: what this device is sending, and
// what the computer holds for the session (sent from here or elsewhere). Each leaves the moment the conversation
// shows it, in the same render, so a message is never on screen twice or not at all.
import type { Message, PcOutboxItem } from '../api/types';
import { needle, sentOf, shownIn, type OutItem, type Sent } from './outbox';

export type PendingEntry = { key: string; text: string; atts: string[]; at: number; out?: OutItem; pc?: PcOutboxItem };

/** Files Claude got with a message, one "@path" line each before its words. */
function split(text: string): { text: string; atts: string[] } {
  const lines = text.split(/\r?\n/), atts: string[] = [];
  for (const line of lines) {
    if (!/^@(?:\/|[A-Za-z]:[\\/])/.test(line)) break;
    atts.push(line.slice(1));
  }
  return { atts, text: atts.length ? lines.slice(atts.length).join('\n') : text };
}

/** How long before its time the computer's copy may have reached the conversation (two clocks, one machine). */
const PC_SLACK_MS = 2000;

export function pendingView(out: OutItem[], pc: PcOutboxItem[], messages: Message[]): PendingEntry[] {
  const byJob = new Map(out.filter(i => i.jobId).map(i => [`ob_${i.jobId}`, i]));
  const entries: PendingEntry[] = out.map(i => ({ key: i.cmid, text: i.text, atts: i.atts ?? [], at: i.at, out: i }));
  for (const p of pc) {
    if (p.state !== 'pending') continue;
    const mine = byJob.get(p.id);
    const entry = mine && entries.find(e => e.out === mine);
    if (entry) entry.pc = p;
    else entries.push({ key: p.id, ...split(p.text), at: p.at, pc: p });
  }
  entries.sort((a, b) => a.at - b.at);
  const sent = (e: PendingEntry): Sent | null => e.out ? sentOf(e.out) : { text: e.text, atts: e.atts, since: e.at - PC_SLACK_MS };
  const shown = shownIn(entries, sent, messages);
  return entries.filter(e => !shown.has(e));
}

/** Queued rows of the conversation that a pending entry already shows. */
export function pendingTexts(entries: PendingEntry[]): Set<string> {
  return new Set(entries.map(e => needle(e.text)));
}
