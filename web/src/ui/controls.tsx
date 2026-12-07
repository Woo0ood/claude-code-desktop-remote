import { useEffect, useId, useState } from 'react';
import { Icon } from './icon';

export const Switch = ({ on, onChange, label, disabled }: { on: boolean; onChange: (on: boolean) => void; label: string; disabled?: boolean }) => (
  <button type="button" role="switch" className="tg" aria-checked={on} aria-label={label} disabled={disabled} onClick={() => onChange(!on)}><i /></button>
);

/** A slider over named steps. `onCommit` fires when it is let go, not on every step passed on the way. */
export function Steps({ value, names, label, ends, onCommit, disabled, reset = 0 }: { reset?: number; value: number; names: string[]; label: string; ends?: [string, string]; onCommit: (i: number) => void; disabled?: boolean }) {
  const [at, setAt] = useState(value);
  useEffect(() => setAt(value), [value, reset]);   // a refused change leaves value as it was: reset puts the handle back
  const max = names.length - 1, commit = () => { if (at !== value) onCommit(at); };
  return (
    <>
      <div className="h">{label}<span>{names[at]}</span></div>
      <input type="range" min={0} max={max} value={at} disabled={disabled} aria-label={label} aria-valuetext={names[at]} style={{ ['--p' as string]: `${5 + (at / max) * 90}%` }}
        onChange={e => setAt(Number(e.target.value))} onPointerUp={commit} onKeyUp={commit} onBlur={commit} />
      {ends && <div className="tk" aria-hidden="true"><span>{ends[0]}</span><span>{ends[1]}</span></div>}
    </>
  );
}

/** One of a few: side by side, or as a list when there may be many or long ones. */
export function Options<V extends string>({ value, options, onPick, label, list, disabled }: {
  value: V | null; options: { id: V; name: string; description?: string }[]; onPick: (v: V) => void;
  label: string; list?: boolean; disabled?: boolean;
}) {
  const prefix = useId();
  return (
    <div className={list ? 'pk' : 'seg'} role="radiogroup" aria-label={label}>
      {options.map(o => {
        const description = o.description ? `${prefix}-${o.id}` : undefined;
        return <button key={o.id} type="button" role="radio" disabled={disabled} aria-checked={o.id === value}
          aria-label={description ? o.name : undefined} aria-describedby={description} onClick={() => onPick(o.id)}>
          {description ? <span className="grow">{o.name}<small id={description}>{o.description}</small></span> : <span className="one">{o.name}</span>}
          {list && <Icon name="ok" />}
        </button>;
      })}
    </div>
  );
}
