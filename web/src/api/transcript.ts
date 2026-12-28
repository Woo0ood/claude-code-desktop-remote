import { useCallback, useEffect, useRef, useState } from 'react';
import { useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query';
import { mergeTail } from '../domain/blocks';
import { call } from './http';
import type { Message, PendingQuestion, SessionDetail, SlimSession, StreamEvents, Transcript } from './types';

export type Loaded = { messages: Message[]; startByte: number | null; hasMore: boolean; question: PendingQuestion | null; meta: SlimSession | null; compacting: number | null };
type Tail = Pick<StreamEvents['messages'], 'messages' | 'startByte' | 'hasMore' | 'pendingQuestion' | 'meta' | 'compacting'>;

export function addTail(s: Loaded | undefined, t: Tail): Loaded {
  const joined = s && t.hasMore ? mergeTail(s.messages, t.messages) : null, meta = t.meta ?? s?.meta ?? null, compacting = t.compacting ?? null;
  return s && joined && joined.length >= s.messages.length - 5
    ? { messages: joined, startByte: s.startByte, hasMore: s.hasMore, question: t.pendingQuestion, meta, compacting }
    : { messages: t.messages, startByte: t.startByte, hasMore: t.hasMore, question: t.pendingQuestion, meta, compacting };
}
export function addOlder(s: Loaded, p: Pick<Transcript, 'messages' | 'startByte' | 'hasMore'>): Loaded {
  const have = new Set(s.messages.map(m => `${m.ts}|${m.role}|${m.text ?? ''}|${m.tools?.[0]?.id ?? ''}`));
  const fresh = p.messages.filter(m => !have.has(`${m.ts}|${m.role}|${m.text ?? ''}|${m.tools?.[0]?.id ?? ''}`));
  return { ...s, messages: [...fresh, ...s.messages], startByte: p.startByte, hasMore: p.hasMore && (fresh.length > 0 || p.startByte !== s.startByte) };
}

export const transcriptKey = (id: string) => ['session', id] as const;
export const putTail = (q: QueryClient, e: StreamEvents['messages']) => q.setQueryData<Loaded>(transcriptKey(e.id), s => addTail(s, e));
export const reloadTranscript = (q: QueryClient, id: string) => q.resetQueries({ queryKey: transcriptKey(id), exact: true });

export function useTranscript(id: string) {
  const q = useQueryClient(), [older, setOlder] = useState(false), busy = useRef(false);
  const query = useQuery({
    queryKey: transcriptKey(id),
    queryFn: async ({ signal }) => {
      const d = await call<SessionDetail>(`/api/session/${encodeURIComponent(id)}?limit=60&view=messages`, { signal });
      return addTail(q.getQueryData<Loaded>(transcriptKey(id)), { ...d.transcript, pendingQuestion: d.transcript.pendingQuestion ?? null, meta: d.meta });
    },
  });
  useEffect(() => setOlder(false), [id]);
  const loadOlder = useCallback(async () => {
    const s = q.getQueryData<Loaded>(transcriptKey(id));
    if (busy.current || !s?.hasMore || s.startByte === null) return;
    busy.current = true; setOlder(true);
    try {
      const d = await call<SessionDetail>(`/api/session/${encodeURIComponent(id)}?limit=60&before=${s.startByte}`);
      q.setQueryData<Loaded>(transcriptKey(id), now => (
        now?.hasMore && now.startByte === s.startByte && now.messages[0]?.ts === s.messages[0]?.ts
          ? addOlder(now, d.transcript) : now
      ));
    } catch { /* scrolling up again tries again */ } finally { busy.current = false; setOlder(false); }
  }, [id, q]);
  return { ...query, loadOlder, loadingOlder: older };
}
