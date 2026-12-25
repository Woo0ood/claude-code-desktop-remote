import type { LiveRow, SlimSession } from '../api/types';
import { stillIgnored, type Ignored } from './ignore-rule';

/** `ignored`: swiped out of In progress on this device and nothing new since; it waits with the quiet sessions. */
export type Row = SlimSession & { live: LiveRow | null; starred: boolean; ignored?: boolean };
export type Groups = { needs: Row[]; running: Row[]; idle: Row[] };

/** Claude waits for an answer. It still calls such a session running. */
export const asking = (l: LiveRow | null | undefined): boolean => !!(l?.approval || l?.question || l?.offer || l?.dialog);
export const needsYou = (s: SlimSession, l: LiveRow | null | undefined): boolean => asking(l) || (!s.running && s.awaiting);

export function groupSessions(list: SlimSession[], live: Record<string, LiveRow>, stars: ReadonlySet<string>, marks: Readonly<Record<string, Ignored>> = {}): Groups {
  const out: Groups = { needs: [], running: [], idle: [] };
  for (const s of list) {
    const l = live[s.id] ?? null, mark = marks[s.id], ignored = !!mark && stillIgnored(mark, s, l);
    const row = { ...s, live: l, starred: stars.has(s.id), ignored };
    (ignored ? out.idle : needsYou(s, l) ? out.needs : s.running ? out.running : out.idle).push(row);
  }
  for (const g of Object.values(out)) g.sort((a: Row, b: Row) => b.at - a.at);
  return out;
}

export type Project = { key: string; name: string; rows: Row[] };
export const byActivity = (a: Row, b: Row): number => b.at - a.at || (a.id < b.id ? -1 : Number(a.id > b.id));

const byName = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

/** Projects A to Z, as Claude Desktop lists them, so they hold still while sessions work; newest session first within each. Scratch and sessions without a project come last. */
export function byProject(rows: Row[], none: string): Project[] {
  const projects = new Map<string, Project>();
  for (const row of rows) {
    const legacyScratch = row.project === undefined && row.cwd?.split(/[\\/]/).includes('scratch-workspaces');
    const key = row.scratch || legacyScratch ? '' : row.project ?? row.cwd ?? '';
    let project = projects.get(key);
    if (!project) {
      const name = key ? row.projectName || key.split(/[\\/]/).filter(Boolean).at(-1) || key : none;
      project = { key, name, rows: [] };
      projects.set(key, project);
    }
    project.rows.push(row);
  }
  const scratch = projects.get('');
  projects.delete('');
  const names = new Map<string, number>();
  for (const project of projects.values()) names.set(project.name, (names.get(project.name) ?? 0) + 1);
  for (const project of projects.values()) {
    if ((names.get(project.name) ?? 0) > 1) project.name = project.key;
    project.rows.sort(byActivity);
  }
  const ordered = [...projects.values()].sort((a, b) => byName.compare(a.name, b.name) || (a.key < b.key ? -1 : Number(a.key > b.key)));
  if (scratch) ordered.push({ ...scratch, rows: scratch.rows.sort(byActivity) });
  return ordered;
}

/** The rows a group shows: the first five (or all, or none when folded), plus any that `keep` holds on screen. */
export function projectPreview(rows: Row[], collapsed: boolean, expanded: boolean, keep?: (row: Row) => boolean) {
  const count = collapsed ? 0 : expanded ? rows.length : 5;
  const visible = rows.filter((row, i) => i < count || !!keep?.(row));
  const shown = new Set(visible);
  return {
    visible,
    remaining: rows.length - visible.length,
    hiddenAttention: rows.some(row => !shown.has(row) && !row.ignored && (row.running || needsYou(row, row.live))),
  };
}

export type SessionBranch = { row: Row; children: SessionBranch[]; forks: number; sideChats: number; forkAttention: boolean };

/** Build the tree from visible candidates. The root determines the section and sort order. */
export function sessionBranches(rows: Row[]): Map<string, SessionBranch> {
  const nodes = new Map<string, SessionBranch>(rows.map(row => [row.id, { row, children: [], forks: 0, sideChats: 0, forkAttention: false }]));
  const parents = new Map<string, string>();
  for (const { row } of nodes.values()) {
    if (row.parent && nodes.has(row.parent.id)) parents.set(row.id, row.parent.id);
  }

  // Old or damaged records can form a cycle. Promote one member so every row still appears.
  const checked = new Set<string>();
  for (const id of parents.keys()) {
    const trail = new Set<string>();
    let next: string | undefined = id;
    while (next && !checked.has(next)) {
      if (trail.has(next)) {
        parents.delete(next);
        break;
      }
      trail.add(next);
      next = parents.get(next);
    }
    for (const member of trail) checked.add(member);
  }

  const roots = new Map<string, SessionBranch>();
  for (const [id, node] of nodes) {
    const parent = parents.get(id);
    if (parent) nodes.get(parent)!.children.push(node);
    else roots.set(id, node);
  }
  const summarize = (node: SessionBranch): void => {
    node.children.sort((a, b) => byActivity(a.row, b.row));
    for (const child of node.children) {
      summarize(child);
      const side = child.row.sideChat === true;
      node.forks += (side ? 0 : 1) + child.forks;
      node.sideChats += (side ? 1 : 0) + child.sideChats;
      node.forkAttention ||= child.forkAttention || (!child.row.ignored && (child.row.running || needsYou(child.row, child.row.live)));
    }
  };
  for (const root of roots.values()) summarize(root);
  return roots;
}
