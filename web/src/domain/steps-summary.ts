import type { Key, T } from '../i18n';
import type { Step } from './blocks';
import { toolKind } from './blocks';

// The line Claude Desktop shows over a run of steps: what was done, by kind in the order it came, then how many
// failed or still run ("Ran 5 commands and stopped a task, 1 failed, 1 still running").
type Kind = 'run' | 'read' | 'edit' | 'create' | 'glob' | 'grep' | 'websearch' | 'fetch' | 'agent' | 'stop' | 'tools' | 'todo' | 'skill' | 'other';

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-/;
const parts = (tool: string) => { const m = /^mcp__(.+?)__(.+)$/.exec(tool); return m ? { server: m[1]!, name: m[2]! } : { server: '', name: tool }; };
// Verbs for the tools seen most in real sessions, as Claude Desktop words them. "+" marks a verb with its own
// count ("Added 2 tasks"); the rest say "… 2 times".
const TOOL_VERBS: Record<string, string> = {
  TaskCreate: '+task_add', TaskUpdate: '+task_update', TaskList: 'task_list', TaskGet: 'task_read', TaskOutput: 'task_output',
  Monitor: 'monitor', SendMessage: 'message', Artifact: 'artifact',
};
const BROWSER_VERBS: Record<string, string> = {
  navigate: 'navigate', browser_batch: 'browser', javascript_tool: 'script', preview_eval: 'script', preview_start: 'preview_start',
  preview_stop: 'preview_stop', preview_logs: 'preview_logs', preview_console_logs: 'preview_logs', read_console_messages: 'console',
  get_page_text: 'page_text', find: 'find', resize_window: 'resize', read_page: 'read_page', read_network_requests: 'network', tabs_create: 'tab',
};
const BROWSER_ACTIONS: Record<string, string> = {
  screenshot: '+shot', zoom: '+shot', left_click: 'click', right_click: 'click', double_click: 'click', triple_click: 'click',
  type: 'type', key: 'key', scroll: 'scroll', scroll_to: 'scroll', wait: 'wait',
};
const TERMINAL_VERBS: Record<string, string> = { run_in_terminal: 'term_run', read_terminal: 'term_read', stop_terminal_tab: 'term_stop', open_terminal_tab: 'term_open' };

/** The verb a step is told with: a key of sum.v.*, "+" first when it counts itself. */
function verbOf(s: Step): string | null {
  if (TOOL_VERBS[s.tool]) return TOOL_VERBS[s.tool]!;
  const { server, name } = parts(s.tool);
  if (!server) return null;
  if (/rowser|chrome/i.test(server)) {
    if (name === 'computer') return BROWSER_ACTIONS[s.action ?? ''] ?? 'browser';
    if (BROWSER_VERBS[name]) return BROWSER_VERBS[name]!;
  }
  if (server === 'terminal' && TERMINAL_VERBS[name]) return TERMINAL_VERBS[name]!;
  if (server === 'ccd_pr') return 'pr';
  if (server === 'ccd_session_mgmt' && name === 'list_events') return 'events';
  if (server === 'ccd_session' && /^(spawn_task|start_session)$/.test(name)) return 'suggest';
  if (/computer-use|remote-devices/.test(server)) return /screenshot$/.test(name) ? 'window_shot' : name.endsWith('list_windows') ? 'windows' : 'app';
  if (UUID.test(server) && /"container"/.test(s.input ?? '')) return /^(read|query)$/.test(name) ? '+doc_read' : /^(update|batch|create)$/.test(name) ? '+doc_edit' : name === 'guide' ? 'doc_guide' : null;
  return null;
}

function kindOf(s: Step): string {
  const tool = s.tool;
  switch (tool) {
    case 'Glob': case 'LS': return 'glob';
    case 'Grep': return 'grep';
    case 'WebSearch': return 'websearch';
    case 'WebFetch': return 'fetch';
    case 'TaskStop': case 'KillShell': case 'KillBash': return 'stop';
    case 'ToolSearch': return 'tools';
    case 'TodoWrite': return 'todo';
    case 'Skill': return 'skill';
  }
  const k = toolKind(tool);
  if (k === 'run' || k === 'read' || k === 'edit' || k === 'create' || k === 'agent') return k;
  const verb = verbOf(s);
  return verb ? 'v:' + verb : 'other:' + tool;
}

/** The past-tense verb for one step of a tool the step kinds do not cover, or null. */
export function stepVerb(s: Step, t: T): string | null {
  const verb = verbOf(s);
  return verb ? t(`sum.v.${verb.replace('+', '')}${verb.startsWith('+') ? '.one' : ''}` as Key) : null;
}

/** The program of a command that is one simple command ("python3 -c …" → python3), else nothing. */
function program(command: string): string | null {
  const c = command.trim();
  if (!c || /&&|\|\||[;|\n]|<</.test(c)) return null;
  const word = c.split(/\s+/).find(w => !/^[A-Za-z_][A-Za-z0-9_]*=/.test(w));
  const name = word?.split('/').pop();
  return name && /^[\w.+-]{1,40}$/.test(name) ? name : null;
}

const toolLabel = (tool: string) => { const { server, name } = parts(tool); return !server ? tool : UUID.test(server) ? name : `${server} · ${name}`; };

const hostOf = (url: string) => { try { return new URL(url).host || null; } catch { return null; } };

export function stepsSummary(steps: Step[], t: T, lang: string): string {
  const order: string[] = [], groups = new Map<string, Step[]>();
  for (const s of steps) {
    const id = kindOf(s);
    if (!groups.has(id)) { groups.set(id, []); order.push(id); }
    groups.get(id)!.push(s);
  }
  const say = (key: string, vars?: Record<string, string | number>) => t(key as Key, vars);
  const phrase = (id: string, list: Step[]): string => {
    const n = list.length, one = n === 1, k = id.startsWith('other:') ? 'other' : id.startsWith('v:') ? 'verb' : id as Kind;
    if (k === 'verb') {
      const verb = id.slice(2), counted = verb.startsWith('+'), base = 'sum.v.' + verb.replace('+', '');
      if (verb === 'navigate' && one) { const host = hostOf(list[0]!.meta); if (host) return say('sum.v.navigate.host', { host }); }
      return counted ? say(`${base}.${one ? 'one' : 'many'}`, { count: n }) : one ? say(base) : say('sum.times', { verb: say(base), count: n });
    }
    switch (k) {
      case 'run': { const p = one ? program(list[0]!.meta) : null; return p ? say('sum.run.prog', { prog: p }) : one ? say('sum.run.one') : say('sum.run.many', { count: n }); }
      case 'grep': return one && list[0]!.meta ? say('sum.grep.one', { pattern: list[0]!.meta }) : say('sum.grep.many', { count: n });
      case 'glob': case 'websearch': case 'tools': case 'todo': return say(`sum.${k}`);
      case 'other': return one ? say('sum.other.one', { name: toolLabel(list[0]!.tool) }) : say('sum.other.many', { name: toolLabel(list[0]!.tool), count: n });
      default: return one ? say(`sum.${k}.one`) : say(`sum.${k}.many`, { count: n });
    }
  };
  const english = lang.startsWith('en');
  const parts = order.map((id, i) => { const p = phrase(id, groups.get(id)!); return english && i > 0 ? p.charAt(0).toLowerCase() + p.slice(1) : p; });
  let line = new Intl.ListFormat(lang, { type: 'conjunction' }).format(parts);
  const failed = steps.filter(s => s.error || s.stopped).length, running = steps.filter(s => !s.done && !s.stopped).length;
  if (failed) line += say('sum.sep') + say('sum.failed', { count: failed });
  if (running) line += say('sum.sep') + say('sum.running', { count: running });
  return line;
}
