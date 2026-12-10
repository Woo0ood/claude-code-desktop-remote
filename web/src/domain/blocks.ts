// Turns a session's messages into what the run log shows: prompts, text, groups of steps, and one-line notes.
import type { Message, ToolUse } from '../api/types';
import { easelOutput } from './easel';
import { isTurnTool } from './next-box';

export type Step = { key: string; tool: string; meta: string; path: string | null; done: boolean; error: boolean; output: string | null; id: string | null; images: Pics | null; action?: string; input?: string; stopped?: boolean };
export type Pics = { row: string; n: number };
export type NoteKind = 'peer' | 'compact' | 'attachment' | 'notice' | 'system' | 'other' | 'output' | 'retry';
export type Block =
  | { k: 'prompt'; key: string; text: string; queued: boolean; ts: string | null; images: Pics | null; pastes: string[]; shell: boolean; target?: { uuid: string } | { at: string } }
  | { k: 'chapter'; key: string; title: string }
  | { k: 'files'; key: string; files: string[]; caption: string }
  | { k: 'widget'; key: string; tool: string; title: string }
  | { k: 'page'; key: string; title: string; url: string | null; path: string | null }
  | ({ k: 'chart'; key: string } & ReturnType<typeof easelOutput>)
  | { k: 'text'; key: string; md: string; ts: string | null; uuid?: string }
  | { k: 'steps'; key: string; steps: Step[]; collapsed: boolean }
  | { k: 'note'; key: string; kind: NoteKind; title: string; text: string }
  | { k: 'answered'; key: string; pairs: { q: string; a: string }[]; dismissed: boolean }
  | { k: 'findings'; key: string; findings: Finding[] };
/** One finding of a code review, as the ReportFindings tool reports it. */
export type Finding = { file: string; line?: number; summary: string; short?: string; severity?: string; scenario?: string };

function findings(input: string): Finding[] | null {
  try {
    const list: unknown = JSON.parse(input)?.findings;
    if (!Array.isArray(list)) return null;
    return list.filter(f => f && typeof f.file === 'string' && typeof f.summary === 'string').map(f => ({
      file: f.file, summary: f.summary,
      ...(typeof f.line === 'number' ? { line: f.line } : {}),
      ...(typeof f.short_summary === 'string' ? { short: f.short_summary } : {}),
      ...(typeof f.severity === 'string' ? { severity: f.severity } : {}),
      ...(typeof f.failure_scenario === 'string' ? { scenario: f.failure_scenario } : {}),
    }));
  } catch {
    return null;
  }
}

const KINDS: [RegExp, 'run' | 'read' | 'edit' | 'create' | 'search' | 'web' | 'agent'][] = [
  [/^(Bash|BashTool|PowerShell)$/, 'run'], [/^Read$/, 'read'], [/^(Edit|MultiEdit|NotebookEdit)$/, 'edit'], [/^Write$/, 'create'],
  [/^(Grep|Glob|LS)$/, 'search'], [/^(WebFetch|WebSearch)$/, 'web'], [/^(Task|Agent)$/, 'agent'],
];
export const toolKind = (name: string) => KINDS.find(([r]) => r.test(name))?.[1] ?? null;

/** One string field out of a tool's input, which the server may have cut off in the middle. */
function field(input: string, name: string): string {
  const m = new RegExp(`"${name}"\\s*:\\s*"((?:[^"\\\\]|\\\\.)*)`).exec(input);
  if (!m) return '';
  try { return JSON.parse(`"${m[1]}"`) as string; } catch { return m[1]!; }
}
function toStep(t: ToolUse, key: string): Step {
  const i = String(t.input ?? ''), path = field(i, 'file_path') || field(i, 'notebook_path') || null;
  const meta = (toolKind(t.name) === 'run' ? field(i, 'command') : path ? path.split(/[\\/]/).pop()! : field(i, 'pattern') || field(i, 'url') || field(i, 'query') || field(i, 'description')) || t.label?.meta || '';
  return { key, tool: t.name, meta: meta.replace(/\s+/g, ' ').trim(), path, done: t.done !== false, error: false, output: null, id: t.id, images: null, action: field(i, 'action'), input: i };
}
const pics = (m: Message): Pics | null => (m.images && m.row ? { row: m.row, n: m.images } : null);
const inside = (s: string, tag: string) => new RegExp(`<${tag}[^>]*>([\\s\\S]*?)(?:</${tag}>|$)`).exec(s)?.[1]?.trim() ?? '';

/** What was typed, without the wrapping the app puts around pasted text, pictures and commands. Null: not something typed. */
function typed(raw: string): { text: string; pastes: string[]; shell: boolean } | { output: string } | null {
  if (/^\s*<bash-input>/.test(raw)) return { text: inside(raw, 'bash-input'), pastes: [], shell: true };
  if (/^\s*<(bash-(stdout|stderr)|local-command-stdout)/.test(raw)) return { output: ['bash-stdout', 'bash-stderr', 'local-command-stdout'].map(t => inside(raw, t)).filter(Boolean).join('\n') };
  if (/<command-name>/.test(raw)) return { text: [inside(raw, 'command-name'), inside(raw, 'command-args')].filter(Boolean).join(' '), pastes: [], shell: false };
  const pastes: string[] = [];
  const text = raw.replace(/<pasted_content[^>]*>([\s\S]*?)<\/pasted_content[^>]*>/g, (_, p: string) => { pastes.push(p.trim()); return ''; }).replace(/^\[Image(?: #\d+|: source: [^\]]*)\]\s*$/gm, '').trim();
  return { text, pastes, shell: false };
}
type ToolResult = { text: string; error?: boolean };
const artifactPublisher = /^mcp__.*artifacts.*__(?:publish_files|publish_version|edit_version)$/;

function publishedPage(text: string): { title: string; url: string } | null {
  const link = /https:\/\/claude\.ai\/[^\s<>"'\\`[\]]+/i.exec(text)?.[0];
  if (!link) return null;
  let depth = 0, end = link.length;
  // A closing parenthesis can end a Markdown link or belong to the URL.
  for (let i = 0; i < link.length; i++) {
    if (link[i] === '(') depth++;
    if (link[i] === ')' && --depth < 0) { end = i; break; }
  }
  const url = link.slice(0, end).replace(/[.,;!?]+$/, '');
  const title = field(text, 'title') || /\bartifact\s+["“]([^"”\n]+)["”]/i.exec(text)?.[1] ||
    /^(?:artifact\s+)?title:\s*(.+)$/im.exec(text)?.[1] || '';
  return { title: title.trim(), url };
}

function inputTitle(input: string): string {
  try {
    const title: unknown = JSON.parse(input)?.title;
    return typeof title === 'string' ? title.trim() : '';
  } catch {
    return '';
  }
}

/** Calls that put something in front of the reader rather than do work. */
function shown(t: ToolUse, key: string, result?: ToolResult): Extract<Block, { k: 'chapter' | 'files' | 'widget' | 'page' | 'chart' | 'findings' }> | null {
  const i = String(t.input ?? '');
  if (t.name === 'ReportFindings') { const list = findings(i); if (list) return { k: 'findings', key, findings: list }; }
  if (/(^|__)ccd_session__mark_chapter$/.test(t.name)) return { k: 'chapter', key, title: field(i, 'title') };
  if (/SendUserFile$/.test(t.name) && t.files?.length) return { k: 'files', key, files: t.files, caption: t.caption ?? '' };
  if (/(^|__)visualize__show_widget$/.test(t.name) && t.id) return { k: 'widget', key, tool: t.id, title: field(i, 'title').replace(/_/g, ' ') || 'widget' };
  if (t.name === 'Artifact' && !/"asset"\s*:\s*true/.test(i)) {
    const path = field(i, 'file_path');
    if (path) return { k: 'page', key, title: field(i, 'description') || field(i, 'title') || path.split('/').pop()!, url: null, path };
  }
  if (artifactPublisher.test(t.name) && result && !result.error) {
    const page = publishedPage(result.text);
    if (page) return { k: 'page', key, title: t.title || inputTitle(i) || page.title, url: page.url, path: null };
  }
  if (t.name === 'mcp__easel__chart' && !result?.error) {
    const output = easelOutput(i, result?.text ?? '');
    if (output.chart || output.summary.length) return { k: 'chart', key, ...output };
  }
  return null;
}

const NOTES: Record<string, NoteKind> = { peer: 'peer', compact: 'compact', attachment: 'attachment', notice: 'notice', system: 'system' };

export function toBlocks(messages: Message[], cliIdle = false): Block[] {
  const lastPrompt = cliIdle ? messages.findLastIndex(m => m.role === 'user' && !m.queued && !m.midTurn) : -1;
  const answered = new Set<string>();
  const out: Block[] = [], byId = new Map<string, Step>(), pages = new Map<string, Extract<Block, { k: 'page' }>>(), seen = new Map<string, number>();
  let group: Extract<Block, { k: 'steps' }> | null = null;
  const keyOf = (m: Message) => { const b = `${m.ts ?? ''}|${m.role}`, n = seen.get(b) ?? 0; seen.set(b, n + 1); return n ? `${b}|${n}` : b; };
  const push = (b: Block) => { group = null; out.push(b); };
  // Rich cards occupy the position of their tool call, even when the result follows other blocks.
  const results = new Map<string, ToolResult>();
  for (const m of messages) {
    if (m.role !== 'result' && m.role !== 'answered') continue;
    for (const id of m.forTools ?? []) answered.add(id);
    for (const result of m.toolResults ?? []) answered.add(result.id);
    if (m.role !== 'result') continue;
    if (m.toolResults) for (const result of m.toolResults) results.set(result.id, result);
    else if (m.forTools?.length === 1) results.set(m.forTools[0]!, { text: m.text ?? '', error: m.error });
  }
  for (const [index, m] of messages.entries()) {
    const key = keyOf(m), text = m.text ?? '';
    if (m.role === 'user' || (m.role === 'system' && /<command-name>|^\s*<local-command-stdout/.test(text))) {
      const x = typed(text), images = pics(m);
      if (x && 'output' in x) {
        if (x.output) push({ k: 'note', key, kind: 'output', title: '', text: x.output });
      } else if (x && (x.text || images || x.pastes.length)) {
        const uuid = m.uuid || m.row;
        const target = m.role === 'user' && !m.queued ? (uuid ? { uuid } : m.ts ? { at: m.ts } : undefined) : undefined;
        push({ k: 'prompt', key, ...x, queued: !!m.queued, ts: m.ts, images, ...(target && { target }) });
      }
      continue;
    }
    if (m.role === 'result') { for (const id of m.forTools ?? []) { const s = byId.get(id); if (s) { s.error = !!m.error; s.output = text || null; s.images = pics(m); } const p = pages.get(id); if (p) p.url = /https:\/\/claude\.ai\/(?:code\/)?artifact\/[\w-]+/.exec(text)?.[0] ?? null; } continue; }
    if (m.role === 'answered') { push({ k: 'answered', key, pairs: (m.pairs ?? []) as { q: string; a: string }[], dismissed: !!m.dismissed }); continue; }
    if (m.role === 'assistant') {
      if (text.trim()) push({ k: 'text', key, md: text, ts: m.ts, ...(m.uuid && { uuid: m.uuid }) });
      (m.tools ?? []).forEach((t, i) => {
        if (isTurnTool(t.name)) return;
        const stopped = cliIdle && index > lastPrompt && t.id != null && !answered.has(t.id);
        const card = stopped ? null : shown(t, `${key}|${i}`, t.id ? results.get(t.id) : undefined);
        if (card) { push(card); if (card.k === 'page' && !card.url && t.id) pages.set(t.id, card); return; }
        if (!group) { group = { k: 'steps', key: `${key}|steps`, steps: [], collapsed: false }; out.push(group); }
        const s = toStep(t, `${key}|${i}`);
        if (stopped) { s.done = false; s.stopped = true; }
        group.steps.push(s);
        if (t.id) byId.set(t.id, s);
      });
      continue;
    }
    if (m.role === 'system' && m.kind === 'retry') { const p = out.at(-1); if (p?.k === 'note' && p.kind === 'retry') out.pop(); push({ k: 'note', key, kind: 'retry', title: '', text }); continue; }
    if (text.trim()) push({ k: 'note', key, kind: NOTES[m.role] ?? 'other', title: m.role === 'peer' ? m.name ?? '' : '', text });
  }
  // As Claude Desktop: every run of steps sits under one line saying what was done; a tap opens it.
  for (const b of out) if (b.k === 'steps') b.collapsed = true;
  return out;
}

const same = (a: Message, b: Message) => a.ts === b.ts && a.role === b.role && (a.text ?? '') === (b.text ?? '') && a.tools?.[0]?.id === b.tools?.[0]?.id;
const alike = (a: Message, b: Message) => a.ts === b.ts && a.role === b.role;
/** What is loaded, with its end replaced by the newest messages. null when they do not touch: something between is missing. */
export function mergeTail(loaded: Message[], tail: Message[]): Message[] | null {
  if (!loaded.length || !tail.length) return tail;
  let at = loaded.findIndex(m => same(m, tail[0]!));
  if (at < 0) at = loaded.findIndex(m => alike(m, tail[0]!));
  return at < 0 ? null : [...loaded.slice(0, at), ...tail];
}
