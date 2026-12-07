import { create } from 'zustand';
import { local } from './local';

const ALLOWED = { lang: ['auto', 'zh-CN', 'en'], theme: ['auto', 'light', 'dark'], size: ['s', 'm', 'l'] } as const;
export type Prefs = { lang: (typeof ALLOWED.lang)[number]; theme: (typeof ALLOWED.theme)[number]; size: (typeof ALLOWED.size)[number]; dense: boolean };
const DEFAULTS: Prefs = { lang: 'en', theme: 'auto', size: 'm', dense: false };
const KEY = 'ccdr.prefs';

function read(): Prefs {
  // Text size and the compact list left the settings page, so stored values for them no longer apply.
  const raw = local.get<Record<string, unknown>>(KEY, {}), out: Record<string, unknown> = { ...DEFAULTS };
  for (const k of ['lang', 'theme'] as const) if ((ALLOWED[k] as readonly unknown[]).includes(raw[k])) out[k] = raw[k];
  return out as Prefs;
}
/** Settings of this device only. */
export const prefs = create<Prefs & { set: (p: Partial<Prefs>) => void }>((set, get) => ({
  ...read(),
  set: p => {
    set(p);
    const { lang, theme, size, dense } = get();
    local.set(KEY, { lang, theme, size, dense });
    applyPrefs();
  },
}));

export const language = (): 'zh-CN' | 'en' => {
  const { lang } = prefs.getState();
  return lang !== 'auto' ? lang : /^zh\b/i.test(navigator.language || '') ? 'zh-CN' : 'en';
};
const wantsDark = () => { const { theme } = prefs.getState(); return theme === 'dark' || (theme === 'auto' && matchMedia('(prefers-color-scheme: dark)').matches); };

export function applyPrefs(): void {
  const c = document.documentElement.classList, { size, dense } = prefs.getState();
  c.toggle('dark', wantsDark()); c.toggle('small', size === 's'); c.toggle('big', size === 'l'); c.toggle('dense', dense);
  document.documentElement.lang = language();
  document.querySelector('meta[name=theme-color]')?.setAttribute('content', wantsDark() ? '#000000' : '#ffffff');
}
