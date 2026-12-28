export type Tab =
  | { kind: 'controls' }
  | { kind: 'pane'; id: string; arg?: string; prTitle?: string }
  | { kind: 'sidechat'; id: string }
  | { kind: 'file'; path: string; source: 'work' | 'sent'; artifact?: true };

export type Side = {
  session: string;
  open: boolean;
  // Remember which surface a tab revealed so closing it can restore the docked preference.
  auto?: 'docked' | 'overlay';
  width: number;
  tabs: Tab[];
  active: string;
  used: Record<string, number>;
};

// TALK_MIN is the conversation width a docked side pane leaves behind. Kept at 360 independently of the split
// columns' MIN_W so lowering the split column minimum does not let the side pane dock into tighter cells.
export const MAX_TABS = 8, SIDE_MIN = 300, SIDE_START = 380, TALK_MIN = 360, OVERLAY_GAP = 48;

export function tabKey(t: Tab): string {
  switch (t.kind) {
    case 'controls': return 'controls';
    case 'pane': return t.arg === undefined ? `pane:${t.id}` : `pane:${t.id}:${t.arg}`;
    case 'sidechat': return `sidechat:${t.id}`;
    case 'file': return `file:${t.source}:${t.path}`;
  }
}

export function fresh(session: string, open: boolean): Side {
  return { session, open, width: SIDE_START, tabs: [{ kind: 'controls' }], active: 'controls', used: {} };
}

export function forSession(s: Side | undefined, session: string, open: boolean): Side {
  return s?.session === session ? s : fresh(session, s?.auto === 'docked' ? false : s?.open ?? open);
}

export function activate(s: Side, key: string, now: number): Side {
  if (!s.tabs.some(tab => tabKey(tab) === key)) return s;
  // A clock tick can cover several actions. Keep their recency in action order.
  const stamp = Math.max(now, Math.max(...Object.values(s.used)) + 1);
  return { ...s, active: key, used: { ...s.used, [key]: stamp } };
}

export function openTab(s: Side, t: Tab, now: number): Side {
  if (!isTab(t)) return s;
  const key = tabKey(t);
  const existing = s.tabs.find(tab => tabKey(tab) === key);
  if (existing) {
    if (existing.kind === 'file' && t.kind === 'file' && !existing.artifact && t.artifact) {
      s = { ...s, tabs: s.tabs.map(tab => tab === existing ? { ...existing, artifact: true } : tab) };
    }
    return activate(s, key, now);
  }
  if (s.tabs.length === MAX_TABS) {
    const oldest = s.tabs.slice(1).map(tabKey).reduce((a, b) =>
      (s.used[a] ?? -Infinity) <= (s.used[b] ?? -Infinity) ? a : b);
    const used = { ...s.used };
    delete used[oldest];
    return activate({ ...s, tabs: [...s.tabs.filter(tab => tabKey(tab) !== oldest), t], used }, key, now);
  }
  return activate({ ...s, tabs: [...s.tabs, t] }, key, now);
}

export function closeTab(s: Side, key: string): Side {
  const index = s.tabs.findIndex(tab => tabKey(tab) === key);
  if (index < 1) return s;
  const used = { ...s.used };
  delete used[key];
  const next = { ...s, tabs: s.tabs.toSpliced(index, 1), used };
  if (s.auto && next.tabs.length === 1) {
    return setOpen(activate(next, 'controls', s.used[key] ?? 0), s.auto === 'overlay' && s.open);
  }
  return s.active === key
    ? activate(next, tabKey(s.tabs[index - 1]!), s.used[key] ?? 0)
    : next;
}

export function setOpen(s: Side, open = s.open): Side {
  return s.open === open && !s.auto ? s : { ...s, open, auto: undefined };
}

export function revealForTab(s: Side, docked: boolean): Side {
  if (docked) return s.open ? s : { ...s, open: true, auto: 'docked' };
  return s.auto ? s : { ...s, auto: 'overlay' };
}

export function fit(cellWidth: number, width: number): { docked: boolean; width: number } {
  if (cellWidth < SIDE_MIN + TALK_MIN) {
    return { docked: false, width: Math.max(0, Math.min(cellWidth - OVERLAY_GAP, width)) };
  }
  return { docked: true, width: Math.max(SIDE_MIN, Math.min(width, cellWidth * 0.7, cellWidth - TALK_MIN)) };
}

export function setWidth(s: Side, width: number, cellWidth: number): Side {
  if (!Number.isFinite(width) || !Number.isFinite(cellWidth)) return s;
  const fitted = fit(cellWidth, width);
  return fitted.docked && fitted.width !== fit(cellWidth, s.width).width ? { ...s, width: fitted.width } : s;
}

const record = (v: unknown): v is Record<string, unknown> => v !== null && typeof v === 'object' && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === 'string' && v !== '';

function isTab(v: unknown): v is Tab {
  if (!record(v)) return false;
  switch (v.kind) {
    case 'controls': return true;
    case 'pane': return text(v.id) && (v.arg === undefined || text(v.arg))
      && (v.prTitle === undefined || (v.id === 'pr' && text(v.arg) && text(v.prTitle)));
    case 'sidechat': return text(v.id);
    case 'file': return text(v.path) && (v.source === 'work' || v.source === 'sent')
      && (v.artifact === undefined || (v.source === 'work' && v.artifact === true));
    default: return false;
  }
}

export function valid(v: unknown): v is Side {
  if (!record(v) || !text(v.session) || typeof v.open !== 'boolean' || typeof v.width !== 'number'
      || (v.auto !== undefined && v.auto !== 'docked' && v.auto !== 'overlay')
      || !Number.isFinite(v.width) || v.width < SIDE_MIN || !text(v.active) || !record(v.used)
      || !Array.isArray(v.tabs) || v.tabs.length > MAX_TABS || v.tabs[0]?.kind !== 'controls'
      || !v.tabs.every(isTab)) return false;

  const keys = new Set(v.tabs.map(tabKey));
  return keys.size === v.tabs.length && keys.has(v.active)
    && Object.entries(v.used).every(([key, stamp]) => keys.has(key) && typeof stamp === 'number' && Number.isFinite(stamp));
}
