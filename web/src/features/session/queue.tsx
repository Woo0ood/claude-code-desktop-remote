import { useQuery } from '@tanstack/react-query';
import { call } from '../../api/http';
import type { PcOutboxItem } from '../../api/types';

/** What the computer is holding for this session until the conversation shows it. */
export function useQueue(id: string): PcOutboxItem[] {
  const r = useQuery({ queryKey: ['pc-outbox'], queryFn: ({ signal }) => call<{ pending: PcOutboxItem[] }>('/api/outbox', { signal }), refetchInterval: q => (q.state.data?.pending.length ? 5000 : false) });
  return (r.data?.pending ?? []).filter(i => i.session === id && i.state === 'pending');
}
