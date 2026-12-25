import { Fragment, useCallback, useEffect, useId, useMemo, useRef, useState, type MouseEvent, type ReactNode } from 'react';
import { Link, useLocation } from 'react-router';
import { useAllSessions, useFound, useLive, useSessions } from '../../api/sessions';
import { byActivity, byProject, groupSessions, needsYou, projectPreview, sessionBranches, type Row, type SessionBranch } from '../../domain/groups';
import { local } from '../../domain/local';
import { panel } from '../../domain/panel';
import { cellKey, cells } from '../../domain/split';
import { isSplit, split } from '../../domain/split-store';
import { ignored } from '../../domain/ignored';
import { stars } from '../../domain/stars';
import { useT, type Key } from '../../i18n';
import { Button, IconButton } from '../../ui/button';
import { forward, rise } from '../../ui/go';
import { Icon } from '../../ui/icon';
import { toast } from '../../ui/toast';
import { shortcut } from '../../ui/shortcut';
import { Menu, MenuLine } from '../../ui/menu';
import { useWide } from '../../ui/wide';
import { SessionItems } from '../controls/session-menu';
import { ConversationSearch } from '../search/conversation-search';
import { OpenSplitItems, openSplit } from '../split/actions';
import { SessionRow, type ForkFold } from './row';
import { useSwipe } from './swipe';
import './lineage.css';

const START = 30, STEP = 50;
const plain = { folder: '', starred: false, archived: false };
type Order = 'state' | 'recent' | 'project';
const COLLAPSED = 'ccdr.projects.collapsed';
const FOLDED_FORKS = 'ccdr.forks.collapsed';
const EXPANDED_SIDE = 'ccdr.sidechats.expanded';
const storedIds = (key: string): ReadonlySet<string> => {
  const value = local.get<unknown>(key, []);
  return new Set(Array.isArray(value) ? value.filter((id): id is string => typeof id === 'string') : []);
};
// The filter sheet is hidden, so arranging and side chats stay at their defaults rather than at a choice
// that could no longer be changed.
const ORDER: Order = 'project';

function SessionGroup({ name, rows, collapsed, onToggle, showingResults, limited, keep, newTo, branches, renderRow }: {
  name: string; rows: Row[]; collapsed: boolean; onToggle: () => void; limited?: boolean;
  showingResults: boolean; keep?: (row: Row) => boolean; newTo?: string; branches?: ReadonlyMap<string, SessionBranch>; renderRow: (row: Row) => ReactNode;
}) {
  const t = useT(), id = useId(), [expanded, setExpanded] = useState(false);
  const folded = collapsed && !showingResults;
  const preview = projectPreview(rows, folded, !limited || expanded, keep);
  const count = (items: Row[]) => items.reduce((sum, row) => sum + 1 + (branches?.get(row.id)?.forks ?? 0), 0);
  const total = count(rows), remaining = total - count(preview.visible);
  const visible = new Set(preview.visible);
  const hiddenAttention = preview.hiddenAttention || rows.some(row => !visible.has(row) && branches?.get(row.id)?.forkAttention);
  return (
    <section className="pj" aria-label={name}>
      <h2 className="gp pj">
        <button type="button" className="group-toggle" aria-expanded={!folded} aria-controls={id} onClick={onToggle} disabled={showingResults}>
          <span className="one" title={name}>{name}</span>
          <span className="num">{total}</span>
          <Icon name="cv" small />
          {hiddenAttention && <span className="group-attention"><span className="vh">{t('group.hiddenAttention')}</span></span>}
        </button>
        {newTo && <Link className="group-new" to={newTo} onClick={forward} viewTransition aria-label={t('group.newIn', { name })} title={t('group.newIn', { name })}><Icon name="plus" small /></Link>}
      </h2>
      <ul id={id} hidden={!preview.visible.length}>{preview.visible.map(renderRow)}</ul>
      {!folded && remaining > 0 && <button type="button" className="more" onClick={() => setExpanded(true)}>{t('group.more', { n: remaining })}</button>}
    </section>
  );
}

export function Overview({ current, host, off, notices, quick }: { current: string | null; host: string; off: boolean; notices?: ReactNode; quick?: (s: Row) => ReactNode }) {
  const t = useT(), list = useSessions(), live = useLive(), starred = stars(s => s.ids), marks = ignored(s => s.marks);
  const [q, setQ] = useState(''), [late, setLate] = useState(''), [f, setF] = useState(plain);
  const order = ORDER;
  const [shown, setShown] = useState(START), [more, setMore] = useState(false);
  const [collapsed, setCollapsed] = useState(() => storedIds(COLLAPSED));
  const [foldedForks, setFoldedForks] = useState(() => storedIds(FOLDED_FORKS));
  const [openSide, setOpenSide] = useState(() => storedIds(EXPANDED_SIDE));
  const showSideChats = true;
  const toggleForks = (id: string) => {
    const next = new Set(foldedForks);
    if (!next.delete(id)) next.add(id);
    local.set(FOLDED_FORKS, [...next]);
    setFoldedForks(next);
  };
  const toggleSide = (id: string) => {
    const next = new Set(openSide);
    if (!next.delete(id)) next.add(id);
    local.set(EXPANDED_SIDE, [...next]);
    setOpenSide(next);
  };
  const toggleGroup = (key: string) => {
    const next = new Set(collapsed);
    if (!next.delete(key)) next.add(key);
    local.set(COLLAPSED, [...next]);
    setCollapsed(next);
  };
  useEffect(() => { const i = setTimeout(() => setLate(q.trim()), 250); return () => clearTimeout(i); }, [q]);
  const wide = useWide(), status = order === 'state';
  const complete = useAllSessions(f.archived, !status || starred.size > 0);
  const found = useFound({ q: late, folder: f.folder, archived: f.archived }, status);
  const narrowed = !!(f.folder || f.starred || f.archived), filtered = !!(q.trim() || narrowed);
  const source = status ? list : complete;

  const { groups, pins, lifted, roots, byID } = useMemo(() => {
    const text = q.trim().toLowerCase(), all = complete.data?.sessions ?? [];
    const page = f.archived ? [] : list.data?.sessions ?? [];
    const extra = late || f.folder || f.archived ? found.data?.sessions ?? [] : [];
    const sessions = status ? [...page, ...extra, ...all.filter(s => starred.has(s.id))] : all;
    const have = new Set<string>(), rows = sessions.filter(s => s.archived === f.archived && (!f.folder || s.cwd === f.folder || s.project === f.folder)
      && (!f.starred || starred.has(s.id)) && (!s.sideChat || showSideChats)
      && (!text || s.title.toLowerCase().includes(text) || (s.cwd ?? '').toLowerCase().includes(text))
      && !have.has(s.id) && !!have.add(s.id));
    const groups = groupSessions(rows, live.rows, starred, marks);
    const ranked = [...groups.needs, ...groups.running, ...groups.idle];
    const lifted = !wide && order === 'project' ? [...groups.needs, ...groups.running]
      .sort((a, b) => Number(needsYou(b, b.live)) - Number(needsYou(a, a.live)) || byActivity(a, b)) : [];
    // In progress is a shortcut: those sessions stay in their project too.
    const roots = sessionBranches(ranked);
    const pins: Row[] = [];
    for (const key of ['needs', 'running', 'idle'] as const) {
      groups[key] = groups[key].filter(row => {
        if (!roots.has(row.id)) return false;
        if (!row.starred) return true;
        pins.push(row);
        return false;
      });
    }
    return { groups, pins: pins.sort(byActivity), lifted, roots, byID: new Map(ranked.map(row => [row.id, row])) };
  }, [complete.data, list.data, found.data, live.rows, starred, marks, q, late, f, status, order, wide, showSideChats]);
  // A session that did something new is back for good: its mark goes, so going quiet again does not hide it.
  useEffect(() => {
    const back = [...byID.values()].filter(row => row.id in marks && !row.ignored).map(row => row.id);
    if (back.length) ignored.getState().drop(back);
  }, [byID, marks]);
  const ignoreRow = useCallback((id: string) => {
    const row = byID.get(id); if (!row) return;
    ignored.getState().ignore(row, row.live);
    toast.show({ text: t('ignore.done'), action: { label: t('ignore.undo'), run: () => ignored.getState().restore(id) } });
  }, [byID, t]);
  const rows = useMemo(() => [...groups.needs, ...groups.running, ...groups.idle], [groups]);
  const recent = useMemo(() => order === 'recent' ? [...rows].sort(byActivity) : null, [order, rows]);
  const scratch = t('group.scratch');
  const projects = useMemo(() => order === 'project' ? byProject(rows, scratch) : null, [order, rows, scratch]);
  const idle = groups.idle.slice(0, filtered ? 200 : shown);
  const canMore = status && !filtered && (groups.idle.length > shown || list.data?.nextOffset != null);
  const showMore = async () => {
    setMore(true);
    try { if (groups.idle.length < shown + STEP && list.data?.nextOffset != null) await list.more(); setShown(n => n + STEP); } catch { /* the button stays */ } finally { setMore(false); }
  };
  // Leaving the page hides it, and some browsers forget where a hidden list was.
  const box = useRef<HTMLDivElement>(null), at = useRef(0);
  useEffect(() => { if (box.current && at.current) box.current.scrollTop = at.current; }, [current]);

  const [pulled, unpull] = useSwipe(box, !wide, ignoreRow), [menu, setMenu] = useState<{ x: number; y: number; s: Row } | null>(null), top = useRef<HTMLElement>(null);
  const { pathname } = useLocation();
  const onSessionPage = pathname === '/' || pathname.startsWith('/s/');
  const layout = split(s => wide && onSessionPage && isSplit(s.layout) ? s.layout : null);
  const canSplit = wide && onSessionPage && (!!current || !!layout);
  const openIds = useMemo(() => new Set(layout ? cells(layout).flatMap(cell => cell.kind === 'session' ? [cell.id] : []) : []), [layout]);
  const openRow = useCallback((id: string, where: 'right' | 'below' = 'right') => {
    openSplit(current, { key: cellKey(), kind: 'session', id }, where, t('split.full'));
  }, [current, t]);
  const visibleRoots = new Set<string>();
  if (wide) {
    const onScreen = (node: SessionBranch): boolean =>
      node.row.id === current || openIds.has(node.row.id) || node.children.some(onScreen);
    for (const [id, root] of roots) if (onScreen(root)) visibleRoots.add(id);
  }
  const keep = wide ? (r: Row) => visibleRoots.has(r.id) : undefined;
  const renderRow = (s: Row, inProject: boolean, depth: number, fold?: ForkFold) => (
    <SessionRow key={s.id} s={s} current={s.id === current} openElsewhere={s.id !== current && openIds.has(s.id)}
      onSplit={canSplit ? openRow : undefined} pulled={s.id === pulled} onPulled={unpull} inProject={inProject}
      canIgnore={!wide && !s.ignored && (s.running || needsYou(s, s.live))}
      depth={depth} fold={fold} parentTitle={s.parentTitle ?? (s.parent ? byID.get(s.parent.id)?.title : undefined)}>
      {quick?.(s)}
    </SessionRow>
  );
  const renderBranch = ({ row, children, forks, sideChats, forkAttention }: SessionBranch, inProject: boolean, depth: number): ReactNode => {
    const onlySide = sideChats > 0 && forks === 0;
    const expanded = !!q.trim() || (onlySide ? openSide.has(row.id) : !foldedForks.has(row.id));
    const total = forks + sideChats;
    const verb = expanded ? 'collapse' : 'expand', one = total === 1 ? 'One' : 'Many';
    const label = t((onlySide ? `lineage.${verb}SideChats${one}` : `lineage.${verb}${one}`) as Key, { n: total });
    const fold: ForkFold | false = total > 0 && { expanded, label, attention: !expanded && forkAttention, disabled: !!q.trim(), toggle: () => (onlySide ? toggleSide(row.id) : toggleForks(row.id)) };
    const foot = fold && (
      <button type="button" className="fork-toggle" aria-expanded={expanded} aria-label={label} title={label}
        disabled={fold.disabled} onClick={fold.toggle}>
        <Icon name="cv" small />{label}
        {fold.attention && <span className="group-attention" title={t('group.hiddenAttention')} />}
      </button>
    );
    return <Fragment key={row.id}>
      {renderRow(row, inProject, depth, wide && fold ? fold : undefined)}
      {expanded && children.map(child => renderBranch(child, inProject, Math.min(depth + 1, 2)))}
      {!wide && foot && <li className="fork-foot" data-depth={Math.min(depth + 1, 2)}>{foot}</li>}
    </Fragment>;
  };
  const renderRoot = (row: Row, project = false) => renderBranch(roots.get(row.id)!, project, 0);
  const part = (name: string, rows: Row[], cls = '') => rows.length > 0 && (
    <section aria-label={name} className={cls || undefined}><h2 className={`gp ${cls}`}><span className="one">{name}</span></h2><ul>{rows.map(row => renderRoot(row))}</ul></section>
  );
  const none = !rows.length && !pins.length && !lifted.length;
  const searching = [...q.trim()].length >= 2;
  const onMenu = (e: MouseEvent) => {
    const id = wide ? (e.target as HTMLElement).closest<HTMLElement>('[data-id]')?.dataset.id : undefined, s = id && byID.get(id);
    if (s) { e.preventDefault(); setMenu({ x: e.clientX, y: e.clientY, s }); }
  };
  const gear = <Link className="ib" to="/settings" onClick={rise} aria-label={t('settings.title')} title={t('settings.title')}><Icon name="gear" /></Link>;
  const find = <label className="sf"><Icon name="search" /><input type="search" value={q} onChange={e => setQ(e.target.value)} placeholder={t('find.sessions')} aria-label={t('find.sessions')} enterKeyHint="search" autoComplete="off" />{wide && <kbd aria-hidden="true">{shortcut({ primary: true, key: 'K' })}</kbd>}</label>;
  const computer = <span className={off ? 'cn off' : 'cn'} role="status"><i /><span className="one">{off ? t('list.hostOff', { host }) : host}</span></span>;
  const schedule = <Link className="sched-link" to="/schedule" onClick={rise}><Icon name="clock" small />{t('schedule.title')}</Link>;
  const projectGroups = projects?.filter(p => p.rows.length > 0).map(p => p.key ? 'project:' + p.key : 'scratch') ?? [];
  const allFolded = projectGroups.length > 0 && projectGroups.every(key => collapsed.has(key));
  const foldAll = () => {
    const next = new Set(collapsed);
    for (const key of projectGroups) if (allFolded) next.delete(key); else next.add(key);
    local.set(COLLAPSED, [...next]);
    setCollapsed(next);
  };
  const folder = projectGroups.length > 0 && !q.trim() && <IconButton icon={allFolded ? 'unfold' : 'fold'} label={t(allFolded ? 'list.expandAll' : 'list.collapseAll')} onClick={foldAll} />;
  const scheduleIcon = <Link className="ib" to="/schedule" onClick={rise} aria-label={t('schedule.title')} title={t('schedule.title')}><Icon name="clock" /></Link>;
  const newTask = <Link className="new-task-btn" to="/new-task" title={`${t('new.title')} (${shortcut({ alt: true, key: 'N' })})`}><Icon name="plus" small />{t('new.title')}<kbd aria-hidden="true">{shortcut({ alt: true, key: 'N' })}</kbd></Link>;
  return (
    <>
      {wide ? <><header className="lh"><IconButton icon="list" label={t('side.hide')} onClick={() => panel.getState().setSide(false)} /><span className="grow" />{folder}{newTask}</header>{find}</>
        : <header className="hd" ref={top}><span className="m1 late" aria-hidden="true">{t('list.title')}</span><span className="caps">{gear}</span></header>}
      <div className="sc list" ref={box} onContextMenu={onMenu} onScroll={e => { const b = e.currentTarget; if (b.clientHeight) at.current = b.scrollTop; top.current?.classList.toggle('on', b.scrollTop > 36); }}>
        {!wide && <div className="lt"><h1>{t('list.title')}</h1><div className="lt-host">{computer}{schedule}</div></div>}
        {notices}
        {source.isPending && <div className="empty" role="status">{t('list.loading')}</div>}
        {source.isError && !source.data && <div className="empty"><p>{t('list.failed')}</p><Button small onClick={() => void source.refetch()}>{t('ui.retry')}</Button></div>}
        {source.data && none && !(status && found.isFetching) && <div className={searching ? 'empty search-titles-empty' : 'empty'}><p>{searching ? t('search.noTitles') : filtered ? t('list.noMatch') : t('list.none')}</p>{filtered && <Button small onClick={() => { setQ(''); setF(plain); }}>{t('filter.clear')}</Button>}</div>}
        {lifted.length > 0 && <SessionGroup name={t('group.active')} rows={lifted} collapsed={false} showingResults={!!q.trim()}
          onToggle={() => {}} renderRow={row => renderRow(row, false, 0)} />}
        {pins.length > 0 && <SessionGroup name={t('group.pinned')} rows={pins} collapsed={collapsed.has('pinned')} showingResults={!!q.trim()}
          onToggle={() => toggleGroup('pinned')} keep={keep} branches={roots} renderRow={row => renderRoot(row)} />}
        {projects?.map(project => {
          const key = project.key ? 'project:' + project.key : 'scratch', rest = project.rows;
          const newTo = project.key ? '/new-task?project=' + encodeURIComponent(project.key) : '/new-task';
          return rest.length > 0 && <SessionGroup key={key} name={project.name} rows={rest} collapsed={collapsed.has(key)} showingResults={!!q.trim()}
            onToggle={() => toggleGroup(key)} limited keep={keep} newTo={newTo} branches={roots} renderRow={row => renderRoot(row, true)} />;
        })}
        {recent && recent.length > 0 && <ul>{recent.map(row => renderRoot(row))}</ul>}
        {status && <>{part(t('group.needs'), groups.needs, 'w')}{part(t('group.running'), groups.running)}{part(t('group.idle'), idle)}</>}
        <ConversationSearch query={q} folder={f.folder} archived={f.archived} starred={f.starred ? starred : null} current={current} showSideChats={showSideChats} />
        {canMore && <button type="button" className="more" disabled={more} onClick={() => void showMore()}>{t('list.more')}</button>}
      </div>
      {wide ? <footer className="ft">{computer}{scheduleIcon}{gear}</footer> : <div className="nw">{find}<Link className="ib" to="/new-task" onClick={forward} viewTransition aria-label={t('new.prompt')} title={t('new.title')}><Icon name="new" /></Link></div>}
      {menu && <Menu key={menu.s.id + menu.x + menu.y} label={menu.s.title} at={menu} onClose={() => setMenu(null)}>
        <SessionItems s={menu.s} />
        {canSplit && menu.s.id !== current && !openIds.has(menu.s.id) &&
          <><MenuLine /><OpenSplitItems onOpen={where => openRow(menu.s.id, where)} /></>}
      </Menu>}
    </>
  );
}
