type RecordRow = Record<string, unknown>;
type Comparison = { label: string; value: number };
type SeriesPoint = { label: string; time: number | null; values: (number | null)[] };
export type EaselChart =
  | { form: 'bars'; unit: string; items: Comparison[] }
  | { form: 'share'; unit: string; items: Comparison[]; rest: number }
  | { form: 'line' | 'columns'; unit: string; series: string[]; points: SeriesPoint[]; log: boolean };

const string = (value: unknown) => typeof value === 'string' ? value.trim() : '';
const record = (value: unknown): value is RecordRow => !!value && typeof value === 'object' && !Array.isArray(value);
function json(text: string): unknown {
  try { return JSON.parse(text) as unknown; } catch { return null; }
}

function delimited(text: string, delimiter: ',' | '\t'): string[][] {
  const rows: string[][] = [];
  let row: string[] = [], field = '', quoted = false;
  for (let i = 0; i < text.length; i++) {
    const ch = text[i]!;
    if (quoted) {
      if (ch === '"' && text[i + 1] === '"') { field += '"'; i++; }
      else if (ch === '"') quoted = false;
      else field += ch;
    } else if (ch === '"' && !field) {
      quoted = true;
    } else if (ch === delimiter) {
      row.push(field.trim());
      field = '';
    } else if (ch === '\n') {
      row.push(field.trim());
      if (row.some(Boolean)) rows.push(row);
      row = [];
      field = '';
    } else {
      field += ch;
    }
  }
  if (quoted) return [];
  row.push(field.trim());
  if (row.some(Boolean)) rows.push(row);
  return rows;
}

export function readEaselData(data: unknown): RecordRow[] {
  if (Array.isArray(data)) return data.filter(record);
  const text = string(data).replace(/^```[^\n]*\n([\s\S]*?)\n```$/, '$1').replace(/\r\n?/g, '\n');
  if (!text) return [];
  if (text.startsWith('[')) {
    const parsed = json(text);
    return Array.isArray(parsed) ? parsed.filter(record) : [];
  }
  const lines = text.split('\n').filter(line => line.trim());
  const splitPipe = (line: string) => line.trim().replace(/^\||\|$/g, '').split(/(?<!\\)\|/).map(cell => cell.trim().replace(/\\\|/g, '|'));
  const divider = lines[1] ? splitPipe(lines[1]) : [];
  const markdown = divider.length >= 2 && divider.every(cell => /^:?-{3,}:?$/.test(cell));
  const [header, ...rows] = markdown
    ? [splitPipe(lines[0]!), ...lines.slice(2).map(splitPipe)]
    : delimited(text, lines[0]?.includes('\t') ? '\t' : ',');
  if (!header || header.length < 2 || header.some(name => !name) || new Set(header).size !== header.length) return [];
  if (rows.some(row => row.length !== header.length)) return [];
  return rows.map(row => Object.fromEntries(header.map((name, i) => [name, row[i]])));
}

function number(value: unknown): number | null {
  if (typeof value === 'number') return Number.isFinite(value) ? value : null;
  const text = string(value);
  if (!/^[+-]?(?:\d{1,3}(?:,\d{3})+|\d+|(?=\.\d))(?:\.\d+)?(?:e[+-]?\d+)?$/i.test(text)) return null;
  const parsed = Number(text.replaceAll(',', ''));
  return Number.isFinite(parsed) ? parsed : null;
}

function timeValue(label: string): number | null {
  if (/^\d{4}-\d{2}(?:-\d{2})?(?:T\d{2}:\d{2}.*)?$/.test(label)) {
    const date = Date.parse(label);
    if (Number.isFinite(date)) return date;
  }
  return number(label);
}

type Totals = { count: number; sum: number; min: number; max: number };
function combined(totals: Totals, combine: unknown): number | null {
  const value = combine === 'mean' ? totals.sum / totals.count
    : combine === 'min' ? totals.min
    : combine === 'max' ? totals.max : totals.sum;
  return Number.isFinite(value) ? value : null;
}

function chartModel(spec: RecordRow): EaselChart | null {
  const form = spec.form;
  if (form !== 'bars' && form !== 'share' && form !== 'line' && form !== 'columns') return null;
  const x = string(spec.x), by = string(spec.by), unit = string(spec.unit).slice(0, 32);
  const y = [...new Set((Array.isArray(spec.y) ? spec.y : [spec.y]).map(string).filter(Boolean))];
  const log = spec.log === true;
  if (!x || !y.length || y.length > 8 || (log && form !== 'line')) return null;
  const rows = readEaselData(spec.data);
  const groups = new Map<string, Map<string, Totals>>();
  for (const row of rows) {
    const category = typeof row[x] === 'number' ? String(row[x]) : string(row[x]);
    const series = by ? (typeof row[by] === 'number' ? String(row[by]) : string(row[by])) : '';
    if (!category || (by && !series)) continue;
    for (const key of y) {
      const value = number(row[key]);
      if (value === null) continue;
      const name = by ? (y.length > 1 ? series + ' · ' + key : series) : key;
      const group = groups.get(category) ?? new Map<string, Totals>();
      const totals = group.get(name) ?? { count: 0, sum: 0, min: value, max: value };
      totals.count++;
      totals.sum += value;
      totals.min = Math.min(totals.min, value);
      totals.max = Math.max(totals.max, value);
      group.set(name, totals);
      groups.set(category, group);
    }
  }
  if (!groups.size) return null;
  const max = form === 'bars' || form === 'share' ? 24 : 8;
  const limit = typeof spec.top === 'number' && Number.isFinite(spec.top) && spec.top > 0
    ? Math.min(max, Math.max(1, Math.floor(spec.top))) : max;
  if (form === 'bars' || form === 'share') {
    const items: Comparison[] = [];
    for (const [category, group] of groups) {
      for (const [series, totals] of group) {
        const value = combined(totals, spec.combine);
        if (value === null) return null;
        items.push({ label: by || y.length > 1 ? category + ' · ' + series : category, value });
      }
    }
    if (form === 'share' && (items.some(item => item.value < 0) || !items.some(item => item.value > 0))) return null;
    items.sort((a, b) => b.value - a.value);
    const shown = items.slice(0, limit);
    if (form === 'bars') return { form, unit, items: shown };
    const rest = items.slice(limit).reduce((sum, item) => sum + item.value, 0);
    return Number.isFinite(rest) ? { form, unit, items: shown, rest } : null;
  }

  // Bound the SVG while leaving longer datasets available in the plain-text summary.
  if (groups.size > 96) return null;
  const scores = new Map<string, number>();
  const values = new Map<string, Map<string, number>>();
  for (const [category, group] of groups) {
    const point = new Map<string, number>();
    for (const [name, totals] of group) {
      const value = combined(totals, spec.combine);
      if (value === null || (log && value <= 0)) return null;
      point.set(name, value);
      scores.set(name, Math.max(scores.get(name) ?? 0, Math.abs(value)));
    }
    values.set(category, point);
  }
  const ordered = by ? [...scores.keys()] : y.filter(key => scores.has(key));
  const series = ordered.length > limit
    ? [...ordered].sort((a, b) => scores.get(b)! - scores.get(a)!).slice(0, limit)
    : ordered;
  const points = Array.from(values, ([label, point]) => ({ label, time: timeValue(label), values: series.map(key => point.get(key) ?? null) }));
  if (points.every(point => point.time !== null)) points.sort((a, b) => a.time! - b.time!);
  return { form, unit, series, points, log };
}

export function easelOutput(input: string, result: string) {
  const parsed = json(input), spec = record(parsed) ? parsed : {};
  const lines = result.split(/\r?\n/).map(line => line.trim()).filter(Boolean);
  const header = /^.*?\bchart\s+["“](.*?)["”](?:\s*·|$)/i.exec(lines[0] ?? '');
  const summary = (header ? lines.slice(1) : lines).map(line => line.replace(/^[-*•]\s+/, ''));
  return { title: string(spec.title) || header?.[1] || '', chart: chartModel(spec), summary };
}

export function formatEaselValue(value: number, unit: string, locale: string): string {
  const number = new Intl.NumberFormat(locale, { maximumSignificantDigits: 5 }).format(value);
  if (!unit) return number;
  if (unit === '%') return number + unit;
  if (/^\p{Sc}$/u.test(unit)) return value < 0 ? '-' + unit + number.slice(1) : unit + number;
  return number + ' ' + unit;
}
