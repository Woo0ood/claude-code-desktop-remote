import type { SlimSession, StreamEvents } from './types';

/** The list after a live update. The stream carries only the top of it, so older rows already loaded stay below. */
export function applySessions(prev: SlimSession[], e: StreamEvents['sessions']): SlimSession[] {
  if (!e.delta) return e.sessions ?? prev;
  const by = new Map(prev.map(s => [s.id, s]));
  for (const r of e.rows ?? []) by.set(r.id, r);
  const order = e.order ?? [], top = new Set(order);
  return [...order.flatMap(id => by.get(id) ?? []), ...prev.filter(s => !top.has(s.id)).map(s => by.get(s.id)!)];
}
