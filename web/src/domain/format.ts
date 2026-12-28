import type { T } from '../i18n';

const two = (n: number) => String(n).padStart(2, '0');
/** A running clock: 1:24, or 1:02:03 past the hour. */
export function elapsed(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000)), h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60);
  return h ? `${h}:${two(m)}:${two(s % 60)}` : `${m}:${two(s % 60)}`;
}
/** Claude Desktop's wording of a wait: 30s, then 2m 05s. */
export function elapsedShort(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000));
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  return m < 60 ? `${m}m ${two(s % 60)}s` : `${Math.floor(m / 60)}h ${two(m % 60)}m`;
}
const short = (n: number) => String(Math.round(n * 10) / 10);
export function tokens(n: number, lang: string): string {
  if (lang === 'zh-CN') return n >= 10000 ? `${short(n / 10000)} 万` : String(n);
  return n >= 1e6 ? `${short(n / 1e6)}M` : n >= 10000 ? `${Math.round(n / 1000)}k` : String(n);
}
/** Local clock time, with a weekday when the reset falls on another day. */
export function limitResetTime(at: number, lang: string, now = Date.now()): string {
  const date = new Date(at), today = new Date(now);
  const laterDay = date.toDateString() !== today.toDateString();
  return new Intl.DateTimeFormat(lang, {
    ...(laterDay ? { weekday: 'long' } : {}), hour: '2-digit', minute: '2-digit', hourCycle: 'h23',
  }).format(date);
}
export function ago(at: number, t: T, now = Date.now()): string {
  const m = Math.floor((now - at) / 60000);
  return m < 1 ? t('time.now') : m < 60 ? t('time.minutes', { n: m }) : m < 1440 ? t('time.hours', { n: Math.floor(m / 60) }) : t('time.days', { n: Math.floor(m / 1440) });
}
const MODEL = /^claude-([a-z]+)-(\d+)(?:-(\d+))?/;
/** "claude-opus-5-5" reads "Opus 5.5"; names that already read well are left alone. */
export function modelName(id: string | null): string {
  const m = id && MODEL.exec(id);
  return m ? `${m[1]![0]!.toUpperCase()}${m[1]!.slice(1)} ${m[2]}${m[3] && m[3].length < 3 ? '.' + m[3] : ''}` : id ?? '';
}
/** The name Claude Desktop shows for a session model: CC Switch routes can rename it (e.g. to the served model). */
export function modelLabel(id: string | null, labels: Record<string, string>): string {
  const base = (id ?? '').replace(/\[[^\]]*\]$/, '').replace(/-20\d{6}$/, '');
  return (base && labels[base]) || (id ? labels[id] : '') || modelName(id);
}
