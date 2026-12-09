import { useEffect, useRef, useState } from 'react';

const still = () => typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches;

/** Keeps the last thing shown for a moment after it goes, so it can fade out instead of vanishing.
 * Returns what to show and whether it is on its way out. */
export function useLinger<T>(value: T | null, ms = 180): [T | null, boolean] {
  const last = useRef(value), [, redraw] = useState(0);
  if (value !== null) last.current = value;
  const leaving = value === null && last.current !== null;
  useEffect(() => {
    if (!leaving) return;
    const timer = setTimeout(() => { last.current = null; redraw(n => n + 1); }, still() ? 0 : ms);
    return () => clearTimeout(timer);
  }, [leaving, ms]);
  return [value ?? last.current, leaving];
}
