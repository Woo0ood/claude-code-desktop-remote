import { useEffect } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { call } from '../../api/http';

const EVERY = 30_000;

// Schedule reads only on a shown screen. Use the last settled read so reopening the screen or
// restoring a tab cannot bypass the interval, even after a failed read.
export function useUsage<R>(path: string, shown = true) {
  const client = useQueryClient();
  const query = useQuery({ queryKey: ['usage', path], queryFn: () => call<R>(path, { timeoutMs: 35_000 }), enabled: false, retry: false });
  const { refetch } = query;
  useEffect(() => {
    if (!shown) return;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let closed = false;
    const schedule = () => {
      clearTimeout(timer);
      if (closed || document.hidden) return;
      const state = client.getQueryState(['usage', path]);
      const last = Math.max(state?.dataUpdatedAt ?? 0, state?.errorUpdatedAt ?? 0);
      const delay = last ? Math.max(0, last + EVERY - Date.now()) : 0;
      timer = setTimeout(async () => {
        if (document.hidden) return;
        await refetch({ cancelRefetch: false });
        schedule();
      }, delay);
    };
    schedule();
    document.addEventListener('visibilitychange', schedule);
    return () => { closed = true; clearTimeout(timer); document.removeEventListener('visibilitychange', schedule); };
  }, [client, path, refetch, shown]);
  return query;
}
