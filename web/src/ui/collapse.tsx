import { useState, type ReactNode } from 'react';
import { useLinger } from './linger';
import './collapse.css';

/** Grows open to its content's height and shrinks shut, keeping the content on screen until it has shut.
 * The content is only mounted while open or shutting; a function is called only then. With `keep`, the empty box
 * stays in the page, hidden, so something can still point at it by its id. */
export function Collapse({ open, keep, id, className, children }: { open: boolean; keep?: boolean; id?: string; className?: string; children: ReactNode | (() => ReactNode) }) {
  const [shown, leaving] = useLinger(open ? true : null, 240), [settled, setSettled] = useState(false);
  if (!shown && !keep) return null;
  const shut = !shown;
  return (
    <div id={id} hidden={shut || undefined} inert={leaving || undefined}
      className={['clp', leaving && 'shut', settled && !leaving && 'settled', className].filter(Boolean).join(' ')}
      onTransitionStart={e => { if (e.target === e.currentTarget) setSettled(false); }}
      onTransitionEnd={e => { if (e.target === e.currentTarget && e.propertyName === 'grid-template-rows') setSettled(!leaving); }}>
      <div className="clp-in">{shut ? null : typeof children === 'function' ? children() : children}</div>
    </div>
  );
}
