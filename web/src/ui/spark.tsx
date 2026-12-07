import { useEffect, useState } from 'react';

const FRAMES = ['·', '✢', '✳', '✶', '✻', '✽', '✻', '✶', '✳', '✢'];
const subs = new Set<(i: number) => void>();
let i = 4, timer: ReturnType<typeof setInterval> | undefined;

/** "It is working." One clock drives every one on the page, and none runs when motion is reduced. */
export function Spark() {
  const [at, setAt] = useState(i);
  useEffect(() => {
    if (matchMedia('(prefers-reduced-motion: reduce)').matches) return;
    subs.add(setAt);
    timer ??= setInterval(() => { if (document.hidden) return; i = (i + 1) % FRAMES.length; subs.forEach(f => f(i)); }, 130);
    return () => { subs.delete(setAt); if (!subs.size) { clearInterval(timer); timer = undefined; } };
  }, []);
  return <span className="spk" aria-hidden="true">{FRAMES[at]}</span>;
}
