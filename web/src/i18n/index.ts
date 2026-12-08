import i18next from 'i18next';
import { createContext, useContext } from 'react';
import { initReactI18next, useTranslation } from 'react-i18next';
import { language, prefs } from '../domain/prefs';
import en from './en.json';
import zh from './zh-CN.json';

export type Key = keyof typeof en;
export type T = (key: Key, vars?: Record<string, string | number>) => string;

void i18next.use(initReactI18next).init({
  resources: { en: { translation: en }, 'zh-CN': { translation: zh } },
  lng: language(), fallbackLng: 'en', keySeparator: false, nsSeparator: false, interpolation: { escapeValue: false },   // React escapes
  initAsync: false,
});
prefs.subscribe(() => { if (i18next.language !== language()) void i18next.changeLanguage(language()); });

export const t: T = (key, vars) => i18next.t(key, vars ?? {}) as string;
export const has = (key: string): key is Key => Object.hasOwn(en, key);
export const CLIBackend = createContext(false);
/** Re-renders the component when the language changes. */
export function useT(): T {
  useTranslation();
  return useContext(CLIBackend) ? cliT : t;
}

const cliT: T = (key, vars) => {
  const variant = key + '.cli';
  return t(has(variant) ? variant : key, vars);
};
