import { useT } from '../../i18n';
import { Elapsed } from '../../ui/elapsed';
import { Spark } from '../../ui/spark';
import type { useStop } from '../controls/stop';

/** Claude Desktop's line while a compaction runs: its dots, elapsed time and the usual wait. */
export function CompactingLine({ since, action }: { since: number; action?: ReturnType<typeof useStop> }) {
  const t = useT();
  return <div className="running-line">
    <Spark />
    <span className="running-step one">{t('live.compacting')}</span>
    <span className="running-metrics"><Elapsed since={since} short /></span>
    <span className="running-metrics">· {t('live.compactHint')}</span>
    {action && <button type="button" className="running-stop" onClick={action.stop} disabled={action.busy} aria-busy={action.busy || undefined}>{t('stop.label')}</button>}
  </div>;
}

/** The /compact prompt while Claude compacts: its transcript row is only written when it ends. */
export function PendingCompactPrompt() {
  return <div className="pm"><div className="pr"><div>/compact</div></div><div className="ma user" aria-hidden="true" /></div>;
}
