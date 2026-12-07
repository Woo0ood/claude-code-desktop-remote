import { useEffect, useState } from 'react';

/** False for a moment after `what` changes: a tap already on its way was meant for what was there before. */
export function useArmed(what: string): boolean {
  const [seen, setSeen] = useState<string | null>(null);
  useEffect(() => { const i = setTimeout(() => setSeen(what), 700); return () => clearTimeout(i); }, [what]);
  return seen === what;
}
