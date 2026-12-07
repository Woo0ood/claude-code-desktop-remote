import { useEffect, useReducer } from 'react';
import { elapsed } from '../domain/format';

/** A clock that counts from a moment, by itself. */
export function Elapsed({ since }: { since: number }) {
  const [, tick] = useReducer((n: number) => n + 1, 0);
  useEffect(() => { const i = setInterval(() => { if (!document.hidden) tick(); }, 1000); return () => clearInterval(i); }, []);
  return <span className="num">{elapsed(Date.now() - since)}</span>;
}
