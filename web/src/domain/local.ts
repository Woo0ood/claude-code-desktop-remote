// Browser storage that never throws: it can be full, switched off, or hold something another version wrote.
export const local = {
  get<T>(key: string, fallback: T): T {
    try {
      const v = JSON.parse(localStorage.getItem(key) ?? 'null') as T | null;
      return v === null || v === undefined ? fallback : v;
    } catch { return fallback; }
  },
  set(key: string, value: unknown): boolean {
    try { localStorage.setItem(key, JSON.stringify(value)); return true; } catch { return false; }
  },
  remove(key: string): void { try { localStorage.removeItem(key); } catch { /* nothing to remove */ } },
};
