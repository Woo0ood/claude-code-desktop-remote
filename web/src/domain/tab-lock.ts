import { local } from './local';

const LEASE_MS = 10000;
type Lease = { id: string; until: number };

/** Runs a job only when no other tab is running it. navigator.locks needs a secure context; without one, a lease in storage. */
export function tabLock(name: string): (fn: () => Promise<void>) => Promise<boolean> {
  const id = Math.random().toString(36).slice(2);
  return async fn => {
    if (navigator.locks) return navigator.locks.request(name, { ifAvailable: true }, async l => { if (!l) return false; await fn(); return true; });
    const held = local.get<Lease | null>(name, null);
    if (held && held.id !== id && held.until > Date.now()) return false;
    const take = () => local.set(name, { id, until: Date.now() + LEASE_MS } satisfies Lease);
    take();
    if (local.get<Lease | null>(name, null)?.id !== id) return false;
    const beat = setInterval(take, LEASE_MS / 3);
    try { await fn(); return true; } finally { clearInterval(beat); local.remove(name); }
  };
}
