import { has, type T } from '../i18n';

export type FailureKind = 'offline' | 'timeout' | 'unpaired' | 'pc-busy' | 'server' | 'refused';
export type Failure = { kind: FailureKind; code: string | null; detail: string | null; data?: Record<string, unknown> };
export class ApiError extends Error {
  constructor(public failure: Failure) { super(failure.code ?? failure.kind); this.name = 'ApiError'; }
}

// The server puts a code in `error`, or a sentence there and the code in `code`, or "CODE: sentence" in one string.
const CODE = /^([A-Z][A-Z0-9_]{2,}|[a-z]+(?:-[a-z]+)+)(?:$|:\s*)([\s\S]*)$/;
const BUSY = new Set(['PC_IN_USE', 'USER_ACTIVE', 'nav-lost']);

export function readFailure(status: number, body: Record<string, unknown> | null): Failure {
  const text = (v: unknown) => (typeof v === 'string' && v ? v : null);
  let code = text(body?.code), detail: string | null = text(body?.message);
  const error = text(body?.error), m = error && CODE.exec(error);
  if (m) { code ??= m[1]!; detail ??= m[2] || null; } else detail ??= error;
  const kind: FailureKind = status === 401 ? 'unpaired' : code && BUSY.has(code) ? 'pc-busy' : !body ? 'offline' : status >= 500 ? 'server' : 'refused';
  return { kind, code, detail, ...(body ? { data: body } : {}) };
}

export const asFailure = (e: unknown): Failure => (e instanceof ApiError ? e.failure : { kind: 'refused', code: null, detail: e instanceof Error ? e.message : null });

/** The sentence to show. The server's own words are English and only offered as details. */
export function failureText(f: Failure, t: T): string {
  if (f.code && has(`error.${f.code}`)) return t(`error.${f.code}` as never);
  return t(`error.${f.kind}` as never);
}
