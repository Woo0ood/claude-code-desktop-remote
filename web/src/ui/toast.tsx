import { create } from 'zustand';
import { useLinger } from './linger';

type Toast = { id: number; text: string; action?: { label: string; run: () => void }; tone?: 'error' };
const store = create<{ now: Toast | null }>(() => ({ now: null }));
let seq = 0, timer: ReturnType<typeof setTimeout> | undefined;

export const toast = {
  show(t: Omit<Toast, 'id'>) {
    clearTimeout(timer);
    store.setState({ now: { ...t, id: ++seq } });
    timer = setTimeout(toast.hide, t.action || t.tone === 'error' ? 6000 : 2800);
  },
  hide() { store.setState({ now: null }); },
};

export function Toaster() {
  const now = store(s => s.now), [shown, leaving] = useLinger(now, 200);
  return (
    <div id="toast" role={shown?.tone === 'error' ? 'alert' : 'status'} aria-live="polite">
      {shown && <div key={shown.id} className={leaving ? 'toast bye' : 'toast'} inert={leaving || undefined}><span>{shown.text}</span>{shown.action && <button type="button" onClick={() => { toast.hide(); shown.action!.run(); }}>{shown.action.label}</button>}</div>}
    </div>
  );
}
