import type { T } from '../i18n';

export const EFFORTS = ['low', 'medium', 'high', 'extra', 'max', 'ultracode'] as const;
export type Effort = (typeof EFFORTS)[number];
export const effortName = (e: string, t: T): string => ((EFFORTS as readonly string[]).includes(e) ? t(`effort.${e as Effort}`) : e);
/** Claude's own word for a level; a new session is started with that one. */
export const forClaude = (e: string): string => (e === 'extra' ? 'xhigh' : e);
export const fromClaude = (e: string | null | undefined): Effort => { const x = e === 'xhigh' ? 'extra' : e; return (EFFORTS as readonly unknown[]).includes(x) ? (x as Effort) : 'medium'; };
