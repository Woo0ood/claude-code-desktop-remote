import { Fragment, useCallback, useEffect, useId, useMemo, useRef, useState, type MouseEvent, type ReactNode } from 'react';
import { Link, useLocation } from 'react-router';
import { useAllSessions, useFolders, useFound, useLive, useSessions } from '../../api/sessions';
import { byActivity, byProject, groupSessions, needsYou, projectPreview, sessionBranches, type Row, type SessionBranch } from '../../domain/groups';
import { local } from '../../domain/local';
import { panel } from '../../domain/panel';
import { cellKey, cells } from '../../domain/split';
import { isSplit, split } from '../../domain/split-store';
import { stars } from '../../domain/stars';
import { useT } from '../../i18n';
import { Button, IconButton } from '../../ui/button';
import { Options, Switch } from '../../ui/controls';
import { forward, rise } from '../../ui/go';
import { Icon } from '../../ui/icon';
import { Menu, MenuLine } from '../../ui/menu';
import { Sheet } from '../../ui/sheet';
import { useWide } from '../../ui/wide';
import { SessionItems } from '../controls/session-menu';
import { ConversationSearch } from '../search/conversation-search';
import { OpenSplitItems, openSplit } from '../split/actions';
import { SessionRow } from './row';
import { useSwipe } from './swipe';
import './lineage.css';

const START = 30, STEP = 50;
const plain = { folder: '', starred: false, archived: false };
type Order = 'state' | 'recent' | 'project';
const COLLAPSED = 'ccdr.projects.collapsed';
const FOLDED_FORKS = 'ccdr.forks.collapsed';
const SIDE_CHATS = 'ccdr.showSideChats';
const storedIds = (key: string): ReadonlySet<string> => {
  const value = local.get<unknown>(key, []);
  return new Set(Array.isArray(value) ? value.filter((id): id is string => typeof id === 'string') : []);
};
const savedOrder = (): Order => {
  const stored = local.get<unknown>('ccdr.order', null);
  return stored === 'state' || stored === 'recent' ? stored : 'project';
};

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
          <Icon name={folded ? 'cv' : 'dn'} small />
          <span className="one" title={name}>{name}</span>
          <span className="num">{total}</span>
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
  const t = useT(), list = useSessions(), live = useLive(), starred = stars(s => s.ids);
  const [q, setQ] = useState(''), [late, setLate] = useState(''), [f, setF] = useState(plain);
  const [order, setOrderNow] = useState(savedOrder), [sheet, setSheet] = useState(false);
  const [shown, setShown] = useState(START), [more, setMore] = useState(false);
  const [collapsed, setCollapsed] = useState(() => storedIds(COLLAPSED));
  const [foldedForks, setFoldedForks] = useState(() => storedIds(FOLDED_FORKS));
  const [showSideChats, setShowSideChats] = useState(() => local.get<unknown>(SIDE_CHATS, false) === true);
  const setSideChats = (value: boolean) => { local.set(SIDE_CHATS, value); setShowSideChats(value); };
  const toggleForks = (id: string) => {
    const next = new Set(foldedForks);
    if (!next.delete(id)) next.add(id);
    local.set(FOLDED_FORKS, [...next]);
    setFoldedForks(next);
  };
  const setOrder = (value: Order) => { local.set('ccdr.order', value); setOrderNow(value); };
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
  const folders = useFolders(sheet || !!f.folder);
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
    const groups = groupSessions(rows, live.rows, starred);
    const ranked = [...groups.needs, ...groups.running, ...groups.idle];
    const lifted = !wide && order === 'project' ? [...groups.needs, ...groups.running]
      .sort((a, b) => Number(needsYou(b, b.live)) - Number(needsYou(a, a.live)) || byActivity(a, b)) : [];
    const liftedIds = new Set(lifted.map(r => r.id));
    const roots = sessionBranches(ranked.filter(r => !liftedIds.has(r.id)));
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
  }, [complete.data, list.data, found.data, live.rows, starred, q, late, f, status, order, wide, showSideChats]);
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

  const [pulled, unpull] = useSwipe(box, !wide), [menu, setMenu] = useState<{ x: number; y: number; s: Row } | null>(null), top = useRef<HTMLElement>(null);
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
  const renderRow = (s: Row, inProject: boolean, depth: number, fold?: ReactNode) => (
    <SessionRow key={s.id} s={s} current={s.id === current} openElsewhere={s.id !== current && openIds.has(s.id)}
      onSplit={canSplit ? openRow : undefined} pulled={s.id === pulled} onPulled={unpull} inProject={inProject}
      depth={depth} fold={fold} parentTitle={s.parentTitle ?? (s.parent ? byID.get(s.parent.id)?.title : undefined)}>
      {quick?.(s)}
    </SessionRow>
  );
  const renderBranch = ({ row, children, forks, forkAttention }: SessionBranch, inProject: boolean, depth: number): ReactNode => {
    const expanded = !foldedForks.has(row.id) || !!q.trim();
    const collapseLabel = forks === 1 ? 'lineage.collapseOne' : 'lineage.collapseMany';
    const expandLabel = forks === 1 ? 'lineage.expandOne' : 'lineage.expandMany';
    const label = t(expanded ? collapseLabel : expandLabel, { n: forks });
    const fold = forks > 0 && (
      <button type="button" className="fork-toggle" aria-expanded={expanded} aria-label={label} title={label}
        disabled={!!q.trim()} onClick={() => toggleForks(row.id)}>
        <Icon name={expanded ? 'dn' : 'cv'} small />{!wide && label}
        {!expanded && forkAttention && <span className="group-attention" title={t('group.hiddenAttention')} />}
      </button>
    );
    return <Fragment key={row.id}>
      {renderRow(row, inProject, depth, wide ? fold : undefined)}
      {expanded && children.map(child => renderBranch(child, inProject, Math.min(depth + 1, 2)))}
      {!wide && fold && <li className="fork-foot" data-depth={Math.min(depth + 1, 2)}>{fold}</li>}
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
  const filter = <IconButton icon="flt" label={t('filter.title')} on={narrowed} onClick={() => setSheet(true)} />;
  const gear = <Link className="ib" to="/settings" onClick={rise} aria-label={t('settings.title')} title={t('settings.title')}><Icon name="gear" /></Link>;
  const find = <label className="sf"><Icon name="search" /><input type="search" value={q} onChange={e => setQ(e.target.value)} placeholder={t('find.sessions')} aria-label={t('find.sessions')} enterKeyHint="search" autoComplete="off" />{wide && <kbd aria-hidden="true">{'⌘ K'}</kbd>}</label>;
  const computer = <Link className={off ? 'cn off' : 'cn'} to="/settings" onClick={rise}><i /><span className="one">{host}</span></Link>;
  return (
    <>
      {wide ? <><header className="lh"><IconButton icon="list" label={t('side.hide')} onClick={() => panel.getState().setSide(false)} /><span className="grow" />{filter}{gear}<Link className="ib" to="/new-task" aria-label={t('new.title')} title={`${t('new.title')} (⌥ N)`}><Icon name="new" /></Link></header>{find}</>
        : <header className="hd" ref={top}><span className="m1 late" aria-hidden="true">{t('list.title')}</span><span className="caps">{filter}{gear}</span></header>}
      <div className="sc list" ref={box} onContextMenu={onMenu} onScroll={e => { const b = e.currentTarget; if (b.clientHeight) at.current = b.scrollTop; top.current?.classList.toggle('on', b.scrollTop > 36); }}>
        {!wide && <div className="lt"><h1>{t('list.title')}</h1>{computer}</div>}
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
      {wide ? <footer className="ft">{computer}</footer> : <div className="nw">{find}<Link className="ib" to="/new-task" onClick={forward} viewTransition aria-label={t('new.prompt')} title={t('new.title')}><Icon name="new" /></Link></div>}
      {menu && <Menu key={menu.s.id + menu.x + menu.y} label={menu.s.title} at={menu} onClose={() => setMenu(null)}>
        <SessionItems s={menu.s} />
        {canSplit && menu.s.id !== current && !openIds.has(menu.s.id) &&
          <><MenuLine /><OpenSplitItems onOpen={where => openRow(menu.s.id, where)} /></>}
      </Menu>}
      <Sheet open={sheet} onClose={() => setSheet(false)} title={t('filter.title')}>
        <div className="fd"><div className="h">{t('filter.order')}</div><Options<Order> label={t('filter.order')} value={order} onPick={setOrder} options={[{ id: 'project', name: t('filter.byProject') }, { id: 'state', name: t('filter.state') }, { id: 'recent', name: t('filter.recent') }]} /></div>
        <div className="gl"><div className="fd"><div className="h">{t('filter.starred')}<Switch label={t('filter.starred')} on={f.starred} onChange={v => setF({ ...f, starred: v })} /></div></div>
          <div className="fd"><div className="h">{t('filter.archived')}<Switch label={t('filter.archived')} on={f.archived} onChange={v => setF({ ...f, archived: v })} /></div></div>
          <div className="fd"><div className="h">{t('lineage.showSideChats')}<Switch label={t('lineage.showSideChats')} on={showSideChats} onChange={setSideChats} /></div></div></div>
        <div className="gh">{t('filter.project')}</div><div className="gl"><Options list label={t('filter.project')} value={f.folder} onPick={v => setF({ ...f, folder: v })}
          options={[{ id: '', name: t('filter.all') }, ...(folders.data?.folders ?? []).slice(0, 40).map(x => ({ id: x.cwd, name: x.ambiguous ? x.cwd : x.name }))]} /></div>
      </Sheet>
    </>
  );
}
