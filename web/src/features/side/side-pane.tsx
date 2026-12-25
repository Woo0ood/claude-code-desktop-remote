import { useQuery } from '@tanstack/react-query';
import { Tabs } from 'radix-ui';
import { useEffect, useId, useLayoutEffect, useMemo, useRef } from 'react';
import { extrasQuery } from '../../api/extras';
import type { Pr, SlimSession } from '../../api/types';
import { panel } from '../../domain/panel';
import { activate, closeTab, fit, revealForTab, setOpen, setWidth, SIDE_MIN, tabKey, type Tab } from '../../domain/side';
import { side, useSide } from '../../domain/side-store';
import { useT } from '../../i18n';
import { IconButton } from '../../ui/button';
import { useLinger } from '../../ui/linger';
import { Controls } from '../controls/controls';
import { PANES } from '../panes';
import { usePaneWidth } from './cell-width';
import { fileName, filePath, isHTML } from './file-reference';
import { FileView, type PreviewCache } from './file-view';
import { openSideTab } from './open';
import { SideChatPane } from '../side-chat/side-chat-pane';
import './side.css';

// Radix interpolates its value into HTML IDs and ARIA ID references.
const tabValue = (key: string) => encodeURIComponent(key);

/** Let the controls in the session's own pane consume the pending menu request. */
export function useAskTarget(paneKey: string, session: string, width: number) {
  const ask = panel(state => state.ask);
  useLayoutEffect(() => {
    if (ask?.id !== session || !width || panel.getState().ask !== ask) return;
    if (Date.now() >= ask.expires) { panel.getState().setAsk(null); return; }
    openSideTab(paneKey, session, { kind: 'controls' }, width);
  }, [ask, paneKey, session, width]);
}

function prTitle(url: string, prs: Pr[]): string | undefined {
  const pr = prs.find(pr => pr.url === url);
  return pr && `${pr.repo} #${pr.number}`;
}

function tabTitle(tab: Tab, t: ReturnType<typeof useT>, prs: Pr[] | undefined): string {
  if (tab.kind === 'controls') return t('controls.title');
  if (tab.kind === 'file') return fileName(filePath(tab.path));
  if (tab.kind === 'sidechat') return t('sidechat.action');
  if (tab.id === 'pr' && tab.arg) {
    return prs ? prTitle(tab.arg, prs) ?? t('pr.title') : tab.prTitle ?? tab.arg;
  }
  const pane = PANES.find(p => p.id === tab.id);
  return pane ? t(pane.title) : tab.id;
}

function PaneDivider({ paneId, title, cellWidth, width, resize }: {
  paneId: string; title: string; cellWidth: number; width: number; resize: (width: number) => void;
}) {
  const t = useT(), grab = useRef({ x: 0, width: 0 });
  const max = fit(cellWidth, Infinity).width;
  return <div className="side-divider" role="separator" tabIndex={0} aria-orientation="vertical"
    aria-label={t('side.resizePane', { title })} aria-controls={paneId} aria-valuemin={SIDE_MIN}
    aria-valuenow={Math.round(width)} aria-valuemax={Math.round(max)}
    onKeyDown={e => {
      if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
      const widths: Record<string, number> = { ArrowLeft: width + 16, ArrowRight: width - 16, Home: SIDE_MIN, End: max };
      if (!Object.hasOwn(widths, e.key)) return;
      e.preventDefault();
      resize(widths[e.key]!);
    }}
    onPointerDown={e => {
      if (!e.isPrimary || e.button !== 0) return;
      e.preventDefault();
      grab.current = { x: e.clientX, width };
      e.currentTarget.setPointerCapture(e.pointerId);
      e.currentTarget.classList.add('drag');
    }}
    onPointerMove={e => {
      if (!e.currentTarget.hasPointerCapture(e.pointerId)) return;
      resize(grab.current.width + grab.current.x - e.clientX);
    }}
    onLostPointerCapture={e => e.currentTarget.classList.remove('drag')} />;
}

export function SidePane({ s, paneKey }: { s: SlimSession; paneKey: string }) {
  const width = usePaneWidth();
  const t = useT(), paneId = useId(), shown = useSide(paneKey, s.id);
  const pane = useRef<HTMLElement>(null);
  const previews = useMemo<PreviewCache>(() => new Map(), [s.id]);
  useEffect(() => {
    const keys = new Set(shown.tabs.map(tabKey));
    for (const key of previews.keys()) if (!keys.has(key)) previews.delete(key);
  }, [previews, shown.tabs]);
  const reveal = side(state => state.revealDocked[paneKey] === s.id);
  const overlay = side(state => state.overlay[paneKey] === true);
  const { data } = useQuery({ ...extrasQuery(s.id), enabled: shown.tabs.some(tab => tab.kind === 'pane' && tab.id === 'pr' && !!tab.arg) });
  const prs = data?.prs;
  const fitted = fit(width, shown.width);
  const { act, setOverlay } = side.getState();
  useLayoutEffect(() => {
    if (!Object.hasOwn(side.getState().cells, paneKey)) act(paneKey, s.id, () => shown);
  }, [act, paneKey, s.id, shown]);
  useLayoutEffect(() => {
    if (!prs) return;
    // Retain the session's last known PR titles across reloads, even if extras is temporarily unavailable.
    const tabs = shown.tabs.map(tab => {
      if (tab.kind !== 'pane' || tab.id !== 'pr' || !tab.arg) return tab;
      const title = prTitle(tab.arg, prs);
      return tab.prTitle === title ? tab : { ...tab, prTitle: title };
    });
    if (tabs.some((tab, i) => tab !== shown.tabs[i])) {
      act(paneKey, s.id, state => state.tabs === shown.tabs ? { ...state, tabs } : state);
    }
  }, [act, paneKey, prs, s.id, shown.tabs]);
  useLayoutEffect(() => {
    if (!reveal || width <= 0) return;
    // Legacy links request a docked reveal. The first usable cell measurement decides it.
    side.setState(state => {
      const revealDocked = { ...state.revealDocked };
      delete revealDocked[paneKey];
      return { revealDocked };
    });
    if (fitted.docked) act(paneKey, s.id, state =>
      state.active === 'controls' ? setOpen(state, true) : revealForTab(state, true));
  }, [act, fitted.docked, paneKey, reveal, s.id, width]);
  const restoreToggle = () => pane.current?.closest('.session-layout')?.querySelector<HTMLButtonElement>('[data-side-toggle]')?.focus();
  useLayoutEffect(() => {
    if (!fitted.docked || !overlay) return;
    if (!shown.open && pane.current?.contains(document.activeElement)) restoreToggle();
    setOverlay(paneKey, false);
  }, [fitted.docked, overlay, paneKey, setOverlay, shown.open]);
  useLayoutEffect(() => () => {
    if (side.getState().overlay[paneKey] === true) setOverlay(paneKey, false);
  }, [paneKey, setOverlay]);
  useAskTarget(paneKey, s.id, width);

  const visible = (fitted.docked && shown.open) || (width > 0 && overlay);
  const now = { shown, fitted, overlay, floating: !fitted.docked && width > 0 && overlay };
  // What was on screen, so a closing pane slides away showing that rather than what closing left behind.
  const last = useRef(now);
  if (visible) last.current = now;
  // Keep the pane mounted until it has slid away; the resize effect can still return focus from a closing overlay.
  const [kept, leaving] = useLinger(visible ? true : null, 260);
  // A pane that opens while the session is on screen slides in; one that is already open when the session opens does not.
  const closedBefore = useRef(false);
  if (!kept) { closedBefore.current = true; return null; }
  const v = visible ? now : last.current;
  const dismissOverlay = () => {
    restoreToggle();
    setOverlay(paneKey, false);
  };
  return <>
    {v.floating && <button type="button" className={leaving ? 'side-scrim bye' : 'side-scrim'} tabIndex={-1}
      aria-label={t('side.dismissOverlay')} onClick={dismissOverlay} />}
    {v.fitted.docked && !leaving && <PaneDivider paneId={paneId} title={s.title} cellWidth={width} width={fitted.width}
      resize={value => act(paneKey, s.id, state => setWidth(state, value, width))} />}
    <aside ref={pane} id={paneId} className={['side-pane', !v.fitted.docked && 'side-overlay', leaving ? 'bye' : closedBefore.current && 'enter'].filter(Boolean).join(' ')}
      inert={leaving || undefined}
      aria-label={t('side.landmark', { title: s.title })} style={{ width: v.fitted.width, ['--side-width' as string]: `${v.fitted.width}px` }}>
      <Tabs.Root key={s.id} className="side-tabs" value={tabValue(v.shown.active)}
        onValueChange={value => act(paneKey, s.id, state => {
          const key = decodeURIComponent(value);
          const next = activate(state, key, Date.now());
          return key === 'controls' ? setOpen(next) : next;
        })}>
        <div className="side-bar">
          <div className="side-tab-scroll" style={{ gridTemplateColumns: `repeat(${v.shown.tabs.length}, max-content)` }}>
            <Tabs.List className="side-tab-list" aria-label={t('side.tabs')}>
              {v.shown.tabs.map(tab => {
                const key = tabKey(tab), title = tabTitle(tab, t, prs);
                return <Tabs.Trigger key={key} className={tab.kind === 'controls' ? 'side-tab one' : 'side-tab one closable'}
                  value={tabValue(key)} title={title}
                  onClick={tab.kind === 'controls' && v.shown.auto ? () => act(paneKey, s.id, state => setOpen(state)) : undefined}
                >{title}</Tabs.Trigger>;
              })}
            </Tabs.List>
            {v.shown.tabs.slice(1).map((tab, i) => {
              const key = tabKey(tab), title = tabTitle(tab, t, prs);
              return <span className="side-tab-close" style={{ gridColumn: i + 2 }} key={key}>
                <IconButton icon="x" label={t('side.closeTab', { title })} onClick={e => {
                  const list = e.currentTarget.closest('.side-tab-scroll');
                  act(paneKey, s.id, state => closeTab(state, key));
                  const updated = side.getState();
                  const visible = v.fitted.docked ? updated.cells[paneKey]?.open : updated.overlay[paneKey];
                  if (!visible) restoreToggle();
                  else requestAnimationFrame(() => list?.querySelector<HTMLElement>('[role="tab"][aria-selected="true"]')?.focus());
                }} />
              </span>;
            })}
          </div>
          {v.overlay && <IconButton icon="x" label={t('ui.close')} data-side-dismiss="" onClick={dismissOverlay} />}
        </div>
        {v.shown.tabs.map(tab => {
          const key = tabKey(tab);
          const active = key === v.shown.active;
          const keepMounted = tab.kind === 'file' && isHTML(tab.path);
          const page = tab.kind === 'pane' ? PANES.find(p => p.id === tab.id) : undefined;
          return <Tabs.Content key={key} value={tabValue(key)} className={tab.kind === 'sidechat' ? 'sc sidechat-tab' : 'sc'}
            forceMount={keepMounted ? true : undefined} hidden={!active}>
            {(active || keepMounted) && (tab.kind === 'controls' ? <Controls s={s} />
              : tab.kind === 'sidechat' ? <div className="conversation"><SideChatPane id={tab.id} header /></div>
                : tab.kind === 'file' ? <FileView id={s.id} path={tab.path} source={tab.source} artifact={tab.artifact} previews={previews} active={active} />
                  : page && <page.Body s={s} arg={tab.arg} />)}
          </Tabs.Content>;
        })}
      </Tabs.Root>
    </aside>
  </>;
}
