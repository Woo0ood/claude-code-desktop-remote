import { useState } from 'react';
import type { PlanItem } from '../../api/types';
import { useT } from '../../i18n';
import { Collapse } from '../../ui/collapse';
import { Icon } from '../../ui/icon';

/** The task list Claude works along: one line, and all of it when opened. Gone once everything is done. */
export function PlanBar({ plan }: { plan: PlanItem[] }) {
  const t = useT(), [open, setOpen] = useState(false), done = plan.filter(p => p.status === 'completed').length;
  if (!plan.length || done === plan.length) return null;
  const now = plan.find(p => p.status === 'in_progress') ?? plan.find(p => p.status === 'pending')!;
  return (
    <div className="pb">
      <button type="button" aria-expanded={open} onClick={() => setOpen(!open)}><svg className="ring" viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="9" /><circle cx="12" cy="12" r="9" pathLength="100" strokeDasharray={`${(done / plan.length) * 100} 100`} /></svg><span className="num">{t('plan.count', { done, all: plan.length })}</span><span className="one grow">{now.text}</span><Icon name="cv" small /></button>
      <Collapse open={open}><ol aria-label={t('plan.title')}>{plan.map((p, i) => <li key={i} className={p.status}><span className="ck1" aria-hidden="true">{p.status === 'completed' && <Icon name="ok" small />}</span><span>{p.text}<span className="vh"> {t(`plan.${p.status}`)}</span></span></li>)}</ol></Collapse>
    </div>
  );
}
