import type { Message } from '../api/types';

export type ScrollPosition = { top: number; height: number; view: number };
export type ScrollIntent = 'up' | 'down' | 'scrollbar' | null;

const end = ({ height, view }: ScrollPosition) => Math.max(0, height - view);
const top = (s: ScrollPosition) => Math.max(0, Math.min(s.top, end(s)));
export const endGap = (s: ScrollPosition) => end(s) - top(s);
export const sameSize = (a: ScrollPosition, b: ScrollPosition) => a.height === b.height && a.view === b.view;

export function nextFollow(following: boolean, intent: ScrollIntent, before: ScrollPosition, now: ScrollPosition): boolean {
  if (!intent || !sameSize(before, now)) return following;
  const moved = top(now) - top(before);
  if (moved < 0 && intent !== 'down') return false;
  return following || (moved > 0 && intent !== 'up' && endGap(now) <= 48);
}

export const showLatest = (following: boolean, s: ScrollPosition) =>
  !following && endGap(s) > Math.max(160, s.view / 3);

const countable = (m: Message) =>
  (m.role === 'assistant' || m.role === 'user') && (m.text?.trim() || m.images || m.tools?.length);
const key = (m: Message) => `${m.role}|${m.uuid || m.row || m.ts || m.tools?.[0]?.id || ''}`;
const time = (m: Message) => m.ts ? Date.parse(m.ts) : NaN;

/** Match transcript rows without their mutable text, usage or tool state. An older page can add rows before the live tail. */
export function countNewMessages(before: readonly Message[], now: readonly Message[]): number {
  if (!before.length) return 0;
  const seen = new Map<string, number>();
  let latest = -Infinity;
  for (const m of before) {
    if (countable(m)) seen.set(key(m), (seen.get(key(m)) ?? 0) + 1);
    const at = time(m);
    if (at > latest) latest = at;
  }
  let count = 0;
  for (const m of now) {
    if (!countable(m)) continue;
    const id = key(m), remaining = seen.get(id) ?? 0;
    if (remaining) seen.set(id, remaining - 1);
    else if (!(time(m) < latest)) count++;
  }
  return count;
}
