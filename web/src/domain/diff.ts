import type { StepDetail } from '../api/types';

export type Line = { t: ' ' | '-' | '+'; n: number | null; s: string };
const str = (v: unknown) => (typeof v === 'string' ? v : ''), lines = (s: string, t: Line['t'], from: number | null): Line[] => (s ? s.split('\n').map((x, i) => ({ t, n: from === null ? null : from + i, s: x })) : []);

/** What a step changed in a file, in pieces; null when it changed none. */
export function changes(d: Pick<StepDetail, 'name' | 'input' | 'patch'>): Line[][] | null {
  if (d.patch?.length) return d.patch.map(h => {
    let a = h.oldStart, b = h.newStart;
    return h.lines.filter(l => l[0] !== '\\').map(l => { const t = (l[0] === '-' || l[0] === '+' ? l[0] : ' ') as Line['t'], n = t === '-' ? a++ : b++; if (t === ' ') a++; return { t, n, s: l.slice(1) }; });
  });
  const i = d.input, swap = (e: Record<string, unknown>) => [...lines(str(e.old_string), '-', null), ...lines(str(e.new_string), '+', null)];
  if (/^(Multi)?Edit$/.test(d.name)) return (Array.isArray(i.edits) ? (i.edits as Record<string, unknown>[]) : [i]).map(swap).filter(x => x.length);
  return d.name === 'Write' && str(i.content) ? [lines(str(i.content), '+', 1)] : null;
}
