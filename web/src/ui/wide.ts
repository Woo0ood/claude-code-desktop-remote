import { useSyncExternalStore } from 'react';

const Q = '(min-width: 900px)';
const sub = (f: () => void) => { const m = matchMedia(Q); m.addEventListener('change', f); return () => m.removeEventListener('change', f); };
/** Three columns side by side, rather than one screen at a time. */
export const useWide = (): boolean => useSyncExternalStore(sub, () => matchMedia(Q).matches);
