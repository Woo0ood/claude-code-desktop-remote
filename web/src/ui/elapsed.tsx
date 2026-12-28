import { useEffect, useReducer } from 'react';
import { elapsed, elapsedShort } from '../domain/format';

/** A clock that counts from a moment, by itself. */
export function Elapsed({ since, short = false }: { since: number; short?: boolean }) {
  const [, tick] = useReducer((n: number) => n + 1, 0);
  useEffect(() => { const i = setInterval(() => { if (!document.hidden) tick(); }, 1000); return () => clearInterval(i); }, []);
  return <span className="num">{short ? elapsedShort(Date.now() - since) : elapsed(Date.now() - since)}</span>;
}
