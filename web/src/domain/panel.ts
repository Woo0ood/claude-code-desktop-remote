import { create } from 'zustand';
import { local } from './local';

type Request = { id: string; what: 'rename' | 'archive' };
type Ask = (Request & { expires: number }) | null;
const ASK_LIFETIME = 3000;
/** The left session list's preference and requests from a session menu. */
export const panel = create<{ side: boolean; ask: Ask; setSide: (side: boolean) => void; setAsk: (ask: Request | null) => void }>(set => ({
  side: local.get<boolean>('ccdr.side', true), ask: null,
  setSide: side => { local.set('ccdr.side', side); set({ side }); }, setAsk: request => {
    const ask = request && { ...request, expires: Date.now() + ASK_LIFETIME };
    set({ ask });
    if (ask) setTimeout(() => set(state => state.ask === ask ? { ask: null } : state), ASK_LIFETIME);
  },
}));
/** Sessions just started: the computer lists them some seconds later. */
export const starting = new Map<string, number>();
