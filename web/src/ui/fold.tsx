import { useState, type ReactNode } from 'react';
import { Collapse } from './collapse';
import { Icon } from './icon';
import './fold.css';

/** A group that shows only its name and a short summary until it is opened. Folded each time it appears. */
export function Fold({ label, summary, className, busy, children }: { label: string; summary?: ReactNode; className?: string; busy?: boolean; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  return (
    <section className={['gl fold', className].filter(Boolean).join(' ')} aria-label={label} aria-busy={busy || undefined}>
      <button type="button" className="ln fold-h" aria-expanded={open} onClick={() => setOpen(!open)}>
        <span className="grow">{label}</span>{summary != null && <span className="val one">{summary}</span>}<Icon name="cv" small />
      </button>
      <Collapse open={open}>{children}</Collapse>
    </section>
  );
}
