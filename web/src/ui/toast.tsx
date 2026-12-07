import { create } from 'zustand';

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
  const now = store(s => s.now);
  return (
    <div id="toast" role={now?.tone === 'error' ? 'alert' : 'status'} aria-live="polite">
      {now && <div key={now.id} className="toast"><span>{now.text}</span>{now.action && <button type="button" onClick={() => { toast.hide(); now.action!.run(); }}>{now.action.label}</button>}</div>}
    </div>
  );
}
