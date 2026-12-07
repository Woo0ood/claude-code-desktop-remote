import { create } from 'zustand';
import { local } from './local';

const KEY = 'baton.favs';
const read = () => { const l = local.get<unknown>(KEY, []); return new Set(Array.isArray(l) ? l.filter((x): x is string => typeof x === 'string') : []); };
/** Starred sessions, kept on this device. */
export const stars = create<{ ids: ReadonlySet<string>; toggle: (id: string) => void }>(set => ({
  ids: read(),
  toggle: id => { const ids = read(); if (!ids.delete(id)) ids.add(id); local.set(KEY, [...ids]); set({ ids }); },
}));
