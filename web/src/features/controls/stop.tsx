import { runJob } from '../../api/jobs';
import { useLive } from '../../api/sessions';
import { useT } from '../../i18n';
import { useAct } from '../../ui/act';
import { toast } from '../../ui/toast';
import { Tip } from '../../ui/tip';

export function useStop(id: string) {
  const t = useT(), live = useLive(), { busy, run } = useAct();
  const stop = (hard = false): void => void run(async () => {
    const r = await runJob<{ unchanged?: boolean }>('/api/ext/halt', hard ? { id, hard: true } : { id });
    toast.show({ text: t(r.unchanged ? 'stop.already' : hard ? 'stop.done' : 'stop.turnDone') });
    void live.refresh();
  }, f => {
    if (f.code !== 'STILL_RUNNING' || hard) return false;
    toast.show({ text: t('error.STILL_RUNNING'), tone: 'error', action: { label: t('stop.force'), run: () => stop(true) } });
    return true;
  });
  return { busy, stop: () => stop(), hardStop: () => stop(true) };
}
/** The square stop button of a list row. */
export function StopSquare({ id, title }: { id: string; title: string }) {
  const t = useT(), { busy, stop } = useStop(id);
  return <Tip label={t('stop.label')}><button type="button" className="sq" disabled={busy} aria-busy={busy || undefined} aria-label={t('stop.named', { title })} onClick={stop}><i /></button></Tip>;
}
