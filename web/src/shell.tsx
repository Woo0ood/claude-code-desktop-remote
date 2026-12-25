import { useEffect, useEffectEvent, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Outlet, useLocation, useMatch, useNavigate, useSearchParams } from 'react-router';
import { call, onUnpaired } from './api/http';
import { onSessions, refreshAll, useLive, useSessions } from './api/sessions';
import { connect, onEvent, onReopen, setBuild } from './api/stream';
import { putTail } from './api/transcript';
import type { DesktopState } from './api/types';
import { needsYou } from './domain/groups';
import { drafts } from './domain/drafts';
import { panel } from './domain/panel';
import { tabKey } from './domain/side';
import { side as sidePanes } from './domain/side-store';
import { cells, shown } from './domain/split';
import { isSplit, split } from './domain/split-store';
import { hasAttachmentDrafts } from './features/attach/use-attachments';
import { updatePush } from './features/notify/push';
import { Overview } from './features/overview/overview';
import { splitDrag } from './features/split/drag';
import { dispatchSplitKey, splitKey } from './features/split/keys';
import { CLIBackend, useT } from './i18n';
import { duoInner, installed, iPhone } from './domain/install';
import { reportSizes, viewportTrail } from './domain/sizes';
import { duoViewport, typingIn, viewportBox } from './domain/viewport';
import { duoRecovery } from './ui/duo-recovery';
import { leave } from './ui/leave';
import { Toaster } from './ui/toast';
import { useWide } from './ui/wide';

export type Boot = { host: string; backend?: 'desktop' | 'cli'; build: string; cdp: boolean; desktop: DesktopState; models: string[]; moreModels: string[] | null; startDefaults: { model?: string; effort?: string } | null; vapid?: string; version?: string };
export const useBoot = () => useQuery({ queryKey: ['boot'], staleTime: 5 * 60000, queryFn: ({ signal }) => call<Boot>('/api/bootstrap', { signal }) });

/** The session on screen: the one in the address, or on a desktop the one that needs you most when the app opens. */
export function useCurrent(): string | null {
  const id = useMatch('/s/:id/*')?.params.id ?? null, home = useLocation().pathname === '/', wide = useWide(), list = useSessions().data?.sessions, live = useLive();
  const [first, setFirst] = useState<string | null>(null);
  const pick = list && (list.find(s => needsYou(s, live.rows[s.id])) ?? list.find(s => s.running) ?? list[0])?.id;
  useEffect(() => { if (!first && pick) setFirst(pick); }, [first, pick]);
  return id ?? (home && wide ? first ?? pick ?? null : null);
}

function useWiring(watched: string[]) {
  const q = useQueryClient(), boot = useBoot().data, opened = useRef(false);
  useEffect(() => { if (boot?.build) setBuild(boot.build); }, [boot?.build]);
  useEffect(() => {
    if (!boot || opened.current) return;
    opened.current = true;
    void updatePush('open', boot.vapid);
  }, [boot]);
  useEffect(() => {
    // A layout measurement can replace this render before the first connection opens.
    let superseded = false;
    queueMicrotask(() => { if (!superseded) connect(watched); });
    return () => { superseded = true; };
  }, [watched]);
  useEffect(() => {
    const off = [onEvent('sessions', e => onSessions(q, e)), onEvent('messages', e => putTail(q, e)), onEvent('outbox', () => void q.invalidateQueries({ queryKey: ['pc-outbox'] })), onReopen(() => refreshAll(q)),
      onEvent('sendresult', () => void q.invalidateQueries({ queryKey: ['pc-outbox'] }))];
    const save = () => drafts.flush(); window.addEventListener('pagehide', save);
    return () => { off.forEach(f => f()); window.removeEventListener('pagehide', save); };
  }, [q]);
}
/** The part that is really visible. An iPhone lays the keyboard over the page instead of making it shorter, and slides the
 *  page to show what is typed. The app follows that part; pulling the page back instead makes both tug at every letter. */
function useVisibleHeight() {
  useLayoutEffect(() => {
    const v = window.visualViewport; if (!v) return;
    const e = document.documentElement, app = installed() && iPhone(); let h = -1, top = -1, keyed = false, told: ReturnType<typeof setTimeout> | undefined; e.classList.toggle('app', app);
    // An app on an iPhone's home screen fills the screen, but is often told a height without the status bar.
    const full = () => (app ? (innerWidth > innerHeight ? Math.min(screen.width, screen.height) : Math.max(screen.width, screen.height)) : window.innerHeight);
    const trail = viewportTrail(), fitDuo = duoViewport();
    let watch: ReturnType<typeof setTimeout> | undefined;
    const recovery = app && duoRecovery(v, () => measure('refit'), () => {
      trail.send('unfold');
      // File drafts only live in this tab. Never discard them or loop on a broken viewport.
      if (hasAttachmentDrafts() || !navigator.onLine) return;
      try {
        const key = 'ccdr.unfoldReload', now = Date.now();
        if (now - Number(sessionStorage.getItem(key)) < 30000) return;
        sessionStorage.setItem(key, String(now));
      } catch { return; }
      drafts.flush();
      leave.reload();
    });
    // Where a box fixed at the top really lands, from the top of what is seen: iOS does not always say.
    const probe = document.createElement('div'); probe.setAttribute('aria-hidden', 'true');
    probe.style.cssText = 'position:fixed;top:0;left:0;width:0;height:100vh;visibility:hidden;pointer-events:none'; document.body.append(probe);
    const measure = (why: string) => {
      const duo = duoInner(), typing = typingIn(document.activeElement);
      const empty = recovery && recovery.observe(duo);
      e.classList.toggle('duo', duo);
      if (!duo && v.scale > 1.01) return;   // leave manual zoom alone on other devices
      const inner = window.innerHeight, origin = probe.getBoundingClientRect().top;
      const reading = { inner, height: v.height, scale: v.scale, origin, typing };
      // During a fold both JS heights can stay at zero, even through a reload.
      // 100vh still tracks the active display. Don't leave the previous screen's box in place.
      const box = duo
        ? fitDuo({ ...reading, width: e.clientWidth, layoutHeight: probe.offsetHeight })
        : viewportBox({ ...reading, app, full: empty ? probe.offsetHeight : full() });
      trail.note(why, { ...reading, offsetTop: v.offsetTop, scrollY: window.scrollY }, box);
      if (box.top !== top) { top = box.top; e.style.setProperty('--vt', `${box.top}px`); }
      const changed = box.keys !== keyed || box.height !== h;
      if (box.keys !== keyed) { keyed = box.keys; e.classList.toggle('keys', box.keys); }
      if (box.height !== h) { h = box.height; e.style.setProperty('--vh', `${box.height}px`); }
      // Closing the keyboard can leave the page slid up. Only then: focus elsewhere may scroll for its own reasons.
      if (changed && !box.keys && v.scale <= 1.01 && window.scrollY) window.scrollTo(0, 0);
      if (app && !box.keys && full() - v.height > 120 && !told) told = setTimeout(reportSizes, 0);   // what the phone said, for the log
      // The odd cases, with how the phone got there, for the log: the app not covering what is seen while typing, or a short page with no keyboard.
      const at = document.getElementById('app')?.getBoundingClientRect();
      if (box.keys && at && (Math.abs(at.top) > 2 || Math.abs(at.bottom - box.height) > 2)) trail.send('misplaced');
      else if (duo && typing && why === 'watch' && v.height > box.height + 2) trail.send('duo');
      else if (app && !empty && !typing && full() - inner > 120) trail.send('short');
      // Keep watching while a field is focused: the keyboard can arrive late or iOS can fail to send any event.
      clearTimeout(watch);
      if (duo && typing) watch = setTimeout(() => { if (document.visibilityState === 'visible') measure('watch'); }, 500);
    };
    // The keyboard moves for a while after the events that announce it, and the last of them is sometimes never sent:
    // look again a few times as it settles. Timers, not every frame: a frame loop would fight menus over layout.
    let later: ReturnType<typeof setTimeout>[] = [];
    const again = () => { later.forEach(clearTimeout); later = [100, 250, 500, 900].map(ms => setTimeout(() => measure(`t${ms}`), ms)); };
    const on = (why: string) => () => { measure(why); again(); };
    const vr = on('vr'), vs = on('vs'), ws = on('ws'), wr = on('wr'), or = on('or'), ps = on('ps');
    // Only focus that can bring up a keyboard, or take it down, matters.
    const typed = (ev: FocusEvent) => {
      if (!typingIn(ev.target as Element | null)) return;
      const entering = ev.type === 'focusin';
      trail.mark(entering ? 'fi' : 'fo');
      // Reserve space on focus, before WebKit can zoom or lose the resize event.
      if (entering && duoInner()) measure('focus');
      again();
    };
    const shown = () => {
      if (document.visibilityState === 'visible') on('vis')();
      else { if (recovery) recovery.cancel(); trail.mark('hid'); }
    };
    on('go')();
    // iOS can scroll the page under the fixed app without moving the visible part, and only the page says so.
    v.addEventListener('resize', vr); v.addEventListener('scroll', vs); window.addEventListener('scroll', ws, { passive: true });
    window.addEventListener('resize', wr); window.addEventListener('orientationchange', or); window.addEventListener('pageshow', ps);
    document.addEventListener('focusin', typed); document.addEventListener('focusout', typed); document.addEventListener('visibilitychange', shown);
    if (app && !told) told = setTimeout(reportSizes, 2500);
    return () => {
      clearTimeout(told); clearTimeout(watch); later.forEach(clearTimeout); probe.remove();
      if (recovery) recovery.cancel();
      v.removeEventListener('resize', vr); v.removeEventListener('scroll', vs); window.removeEventListener('scroll', ws);
      window.removeEventListener('resize', wr); window.removeEventListener('orientationchange', or); window.removeEventListener('pageshow', ps);
      document.removeEventListener('focusin', typed); document.removeEventListener('focusout', typed); document.removeEventListener('visibilitychange', shown);
    };
  }, []);
}
/** Signed out elsewhere: the server's own page at "/" says how to come back. And a tapped notification opens its session. */
function useOutside() {
  const nav = useNavigate();
  useEffect(() => { let once = false; return onUnpaired(() => { if (once) return; once = true; drafts.flush(); leave.to('/'); }); }, []);
  useEffect(() => {
    const sw = navigator.serviceWorker; if (!sw) return;
    const on = (e: MessageEvent) => { const d = e.data as { type?: string; id?: string } | null; if (d?.type === 'open-session' && d.id) void nav(`/s/${encodeURIComponent(d.id)}`); };
    sw.addEventListener('message', on);
    return () => sw.removeEventListener('message', on);
  }, [nav]);
}
const escapeOverlay = ':is([role="dialog"], [role="alertdialog"], [role="menu"], [role="listbox"]):not([data-state="closed"]):not([hidden]):not([aria-hidden="true"])';
const escapeControl = 'input, textarea, select, button, a[href], [contenteditable], [role="separator"]';

function useShortcuts(wide: boolean, splitEnabled: boolean, splitSession: string | null) {
  const nav = useNavigate(), { pathname } = useLocation();
  const onSplitKey = useEffectEvent((e: KeyboardEvent) => {
    const command = splitKey(e);
    if (!command) return false;
    if (splitEnabled) dispatchSplitKey(command, e, splitSession);
    return true;
  });
  useEffect(() => {
    let typed = 0;
    let composing: EventTarget | null = null;
    const beginComposition = (e: CompositionEvent) => { composing = e.target; };
    const endComposition = () => { composing = null; };
    const claimedEscape = new WeakSet<KeyboardEvent>();
    const beforeKey = (e: KeyboardEvent) => {
      // Capture open layers before their dismissal handlers can remove them.
      if (wide && e.code === 'Escape' && (splitDrag.getState().active || document.querySelector(escapeOverlay))) claimedEscape.add(e);
    };
    const on = (e: KeyboardEvent) => {
      if (e.isComposing || e.keyCode === 229) { typed = Date.now(); return; }
      if (onSplitKey(e)) return;
      const cmd = e.metaKey || e.ctrlKey;
      if (!cmd && e.key.length === 1) typed = Date.now();
      if (cmd && e.key.toLowerCase() === 'k') { e.preventDefault(); const p = panel.getState(), find = () => document.querySelector<HTMLInputElement>('#side input[type=search]')?.focus(); if (p.side) find(); else { p.setSide(true); setTimeout(find, 50); } }
      else if (e.altKey && !cmd && e.code === 'KeyN') { e.preventDefault(); void nav('/new-task', { state: { from: pathname } }); }   // Alt+N types a character on a Mac: not wanted here
      else {
        const escape = wide && e.code === 'Escape' && !cmd && !e.altKey && !e.shiftKey;
        if (!(escape || (cmd && (e.key === '.' || e.key === 'Enter')))) return;
        const split = document.querySelector('.cell[data-cell]');
        const action = escape || e.key === '.' ? 'stop' : 'go';
        const scope = split ? document.querySelector('.cell[aria-current]') : escape ? document.getElementById('main') : document;
        const target = e.target instanceof Element ? e.target : null;
        const from = split && target?.closest('.cell[data-cell]');
        if (from && from !== scope) return;
        if (escape) {
          // This listener runs after the command picker and Radix dismissal handlers.
          if (e.defaultPrevented || e.repeat || composing === e.target ||
              claimedEscape.has(e) || scope?.querySelector('.command-picker')) return;
          const dismissPane = scope?.querySelector<HTMLButtonElement>('[data-side-dismiss]');
          if (dismissPane) {
            e.preventDefault();
            dismissPane.click();
            return;
          }
          if (target && target !== document.body && target !== document.documentElement &&
              (!scope?.contains(target) || target.closest('.side-pane') ||
                (target.closest(escapeControl) && !target.closest('form.in')))) return;
        }
        const b = scope?.querySelector<HTMLButtonElement>(`[data-key-for="${action}"]:not(:disabled)`);
        if (b && !(b.dataset.calm && Date.now() - typed < 1500)) { e.preventDefault(); b.click(); }   // data-calm: not at the end of typing something else
      }
    };
    window.addEventListener('compositionstart', beginComposition, true);
    window.addEventListener('compositionend', endComposition, true);
    window.addEventListener('keydown', beforeKey, true);
    window.addEventListener('keydown', on);
    return () => {
      window.removeEventListener('compositionstart', beginComposition, true);
      window.removeEventListener('compositionend', endComposition, true);
      window.removeEventListener('keydown', beforeKey, true);
      window.removeEventListener('keydown', on);
    };
  }, [nav, pathname, wide]);
}

export function Shell({ quick, notices }: { quick?: React.ComponentProps<typeof Overview>['quick']; notices?: ReactNode }) {
  const t = useT(), side = panel(s => s.side), wide = useWide(), path = useLocation().pathname, home = path === '/', over = !wide && /^\/(settings|schedule)/.test(path), [params] = useSearchParams(), nav = useNavigate(), plainCurrent = useCurrent(), boot = useBoot().data, list = useSessions().data;
  const sessionRoute = useMatch('/s/:id/:pane?'), layout = split(s => s.layout), cols = split(s => s.cols);
  const splitEnabled = wide && (home || !!sessionRoute);
  const hasNewTask = layout?.cols[0]?.cells[0]?.kind === 'new';
  const showSplit = splitEnabled && isSplit(layout);
  const grid = showSplit || (splitEnabled && hasNewTask) ? layout : null;
  const focused = grid && cells(grid).find(cell => cell.key === grid.focus);
  const current = grid ? focused?.kind === 'session' ? focused.id : null : plainCurrent;
  const old = params.get('s');
  useEffect(() => { if (old) void nav(`/s/${encodeURIComponent(old)}`, { replace: true }); }, [old, nav]);
  const panes = sidePanes(s => s.cells), overlays = sidePanes(s => s.overlay);
  const watched = useMemo(() => {
    const base = !grid ? (current ? [current] : []) : (() => {
      const ids = shown(grid, cols).flatMap(i => grid.cols[i]!.cells.flatMap(cell =>
        cell.kind === 'session' && cell.key !== grid.focus ? [cell.id] : []));
      return current ? [current, ...ids] : ids;
    })();
    // A side chat open in a side pane tab is watched too, so its turns arrive as they happen.
    const chats = Object.entries(panes).flatMap(([key, pane]) => {
      if (!base.includes(pane.session) || !(pane.open || overlays[key] === true)) return [];
      const tab = pane.tabs.find(item => tabKey(item) === pane.active);
      return tab?.kind === 'sidechat' ? [tab.id] : [];
    });
    return [...new Set([...base.slice(0, 1), ...chats, ...base.slice(1)].filter(Boolean))];
  }, [cols, current, grid, panes, overlays]);
  useWiring(watched); useShortcuts(wide, splitEnabled, current); useVisibleHeight(); useOutside();
  useLayoutEffect(() => { const c = document.documentElement.classList; c.toggle('d', wide); c.toggle('m', !wide); c.toggle('home', home); c.toggle('over', over); c.toggle('noside', wide && !side); }, [wide, home, over, side]);
  return (
    <CLIBackend.Provider value={boot?.backend === 'cli'}>
      <div id="app"><aside id="side" aria-label={t('list.title')} inert={wide ? !side : over}><Overview current={current} host={boot?.host ?? t('app.name')} off={!!list && !list.cdp} notices={notices} quick={quick} /></aside><Outlet /></div>
      <Toaster />
    </CLIBackend.Provider>
  );
}
