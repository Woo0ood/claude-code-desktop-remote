import type { ComponentType, ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { extrasQuery } from '../api/extras';
import { useMatch, useSearchParams } from 'react-router';
import type { SlimSession } from '../api/types';
import { useSide } from '../domain/side-store';
import { useT, type Key } from '../i18n';
import { useGo } from '../ui/go';
import { Icon, type IconName } from '../ui/icon';
import { MenuItem, MenuLine } from '../ui/menu';
import { Sheet } from '../ui/sheet';
import { ChangesAvailable, ChangesPane } from './changes/changes';
import { Files } from './files/files';
import { useHasPr } from './pr/api';
import { PrPane } from './pr/pr-pane';
import { TasksPane, useTasks } from './tasks/tasks';
import { SideLink, tabHref, useSideOpen } from './side/open';
import { usePaneKey } from './side/pane-key';
import { useSideChats } from './side-chat/side-chat';
import { NewSideChat, SideChatsPane } from './side-chat/side-chats-pane';

/**
 * Pages about one session. The controls and the session menu use PANES to list them.
 * They open as cell tabs on desktop and use /s/<id>/<pane> sheets on phones.
 * - `show` hides an entry by what the session already says.
 * - `Available` wraps the entry and renders it only once its own reading says there is something to show.
 * - `Hint` is a short live line under the title (e.g. how many are running).
 * - `Rows` replaces the entry's one row in the controls with rows of its own (it gets the usual row as children).
 * - `compact` opens the pane as a small sheet on a phone, like the controls, rather than a full page.
 */
export type Pane = {
  id: string; icon: IconName; title: Key; hint?: Key; show?: (s: SlimSession) => boolean; wide?: boolean; compact?: boolean;
  Available?: ComponentType<{ s: SlimSession; children: ReactNode }>; Hint?: ComponentType<{ s: SlimSession }>; Body: ComponentType<{ s: SlimSession; arg?: string }>;
  Rows?: ComponentType<{ s: SlimSession; children: ReactNode }>;
};

const PrAvailable = ({ s, children }: { s: SlimSession; children: ReactNode }) => (useHasPr(s) ? children : null);
/** The PRs the session itself opened or mentioned, one row each; without any, the row for the branch's PR. */
function PrRows({ s, children }: { s: SlimSession; children: ReactNode }) {
  const t = useT(), prs = useQuery(extrasQuery(s.id)).data?.prs ?? [], replace = useOverSheet();
  if (!prs.length) return <PrAvailable s={s}>{children}</PrAvailable>;
  return prs.map(p => {
    const state = p.state?.toLowerCase(), label = state === 'open' || state === 'draft' || state === 'merged' || state === 'closed' ? t(`pr.${state}`) : null;
    return <SideLink key={p.url} id={s.id} tab={{ kind: 'pane', id: 'pr', arg: p.url }} replace={replace} className={`ln pr-row ${state ?? ''}`}><Icon name="share" /><span className="grow">{p.repo} #{p.number}{label && <small className="one">{label}</small>}</span><Icon name="cv" small /></SideLink>;
  });
}
// Polled while the session is on screen, so the row shows tasks as they start and end.
const TasksAvailable = ({ s, children }: { s: SlimSession; children: ReactNode }) => ((useTasks(s.id, true).data?.tasks?.length ?? 0) > 0 ? children : null);
function TasksHint({ s }: { s: SlimSession }) {
  const t = useT(), n = useTasks(s.id, true).data?.tasks?.length ?? 0;
  return n ? <>{t('tasks.count', { n })}</> : null;
}
const SideChatsAvailable = ({ s, children }: { s: SlimSession; children: ReactNode }) => (useSideChats(s.id).length > 0 ? children : null);
/** The side chats row (when there are any) and, always, a row that starts a new one straight from the controls. */
function SideChatRows({ s, children }: { s: SlimSession; children: ReactNode }) {
  return <>{useSideChats(s.id).length > 0 && children}<NewSideChat s={s} /></>;
}
function SideChatsHint({ s }: { s: SlimSession }) {
  const n = useSideChats(s.id).length;
  return n ? <>{n}</> : null;
}

export const PANES: Pane[] = [
  { id: 'tasks', icon: 'jobs', title: 'tasks.title', Available: TasksAvailable, Hint: TasksHint, wide: false, Body: TasksPane },
  { id: 'sidechats', icon: 'chat', title: 'sidechat.title', Available: SideChatsAvailable, Hint: SideChatsHint, Rows: SideChatRows, compact: true, Body: SideChatsPane },
  { id: 'pr', icon: 'share', title: 'pr.title', Available: PrAvailable, Rows: PrRows, Body: PrPane },
  { id: 'changes', icon: 'file', title: 'chg.title', Available: ChangesAvailable, Body: ChangesPane },
  { id: 'files', icon: 'dir', title: 'files.title', wide: false, Body: Files },
];

const shown = (s: SlimSession) => PANES.filter(p => !p.show || p.show(s));

function Entry({ p, s, children }: { p: Pane; s: SlimSession; children: ReactNode }) {
  return p.Available ? <p.Available s={s}>{children}</p.Available> : children;
}
function Sub({ p, s, t }: { p: Pane; s: SlimSession; t: ReturnType<typeof useT> }) {
  return p.Hint ? <small className="one"><p.Hint s={s} /></small> : p.hint ? <small className="one">{t(p.hint)}</small> : null;
}

/** On a phone, a pane opened from another sheet takes that sheet's place in history. */
const useOverSheet = () => !!useMatch('/s/:id/:pane');

/** Rows in the session's controls, one per pane. */
export function PaneLinks({ s }: { s: SlimSession }) {
  const t = useT(), list = shown(s), replace = useOverSheet();
  return list.length ? <div className="gl pane-links">{list.map(p => {
    const row = <SideLink id={s.id} tab={{ kind: 'pane', id: p.id }} replace={replace} className="ln"><Icon name={p.icon} /><span className="grow">{t(p.title)}<Sub p={p} s={s} t={t} /></span><Icon name="cv" small /></SideLink>;
    return p.Rows ? <p.Rows key={p.id} s={s}>{row}</p.Rows> : <Entry key={p.id} p={p} s={s}>{row}</Entry>;
  })}</div> : null;
}
/** Items in the session's menu on a desktop, one per pane, then a line. */
export function PaneItems({ s }: { s: SlimSession }) {
  const t = useT(), go = useGo(), list = shown(s), open = useSideOpen();
  const active = useSide(usePaneKey(s.id), s.id).active;
  return <>{list.map(p => {
    const tab = { kind: 'pane', id: p.id } as const;
    return <Entry key={p.id} p={p} s={s}><MenuItem icon={p.icon} current={!!open && active === 'pane:' + p.id}
      onPick={() => open ? open(s.id, tab) : go.to(tabHref(s.id, tab))}>{t(p.title)}{p.Hint && <span className="dim"><p.Hint s={s} /></span>}</MenuItem></Entry>;
  })}{list.length > 0 && <MenuLine />}</>;
}
/** The pane that the address asks for, over the session. */
export function PaneSheet({ s }: { s: SlimSession }) {
  const t = useT(), go = useGo(), m = useMatch('/s/:id/:pane'), [params] = useSearchParams();
  const p = PANES.find(x => x.id === m?.params.pane);
  const arg = p?.id === 'pr' ? params.get('pr') || undefined : undefined;
  return <Sheet open={!!p} full={!p?.compact} wide={p?.wide ?? true} title={p ? t(p.title) : ''} onClose={() => go.back(`/s/${encodeURIComponent(s.id)}`)}>{p && <p.Body s={s} arg={arg} />}</Sheet>;
}
