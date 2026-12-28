import { useEffect } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { create } from 'zustand';
import { call } from '../../api/http';

const EVERY = 30_000;

/** A screen that knows the context changed (a compaction ended) makes the usage read due now. */
export const usageRefresh = create<{ at: Record<string, number> }>(() => ({ at: {} }));
export const refreshUsage = (id: string): void => { usageRefresh.setState(s => ({ at: { ...s.at, [id]: Date.now() } })); };

// Schedule reads only on a shown screen. The interval starts at the last settled read, even
// after a failure. A refresh cutoff makes the read due as soon as the screen is visible.
export function useUsage<R>(path: string, shown = true, refreshAfter = 0) {
  const client = useQueryClient();
  const query = useQuery({ queryKey: ['usage', path], queryFn: ({ signal }) => call<R>(path, { timeoutMs: 35_000, signal }), enabled: false, retry: false });
  const { refetch, dataUpdatedAt, errorUpdatedAt } = query;
  useEffect(() => {
    if (!shown) return;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const schedule = () => {
      clearTimeout(timer);
      if (document.hidden) return;
      const state = client.getQueryState(['usage', path]);
      const last = Math.max(state?.dataUpdatedAt ?? 0, state?.errorUpdatedAt ?? 0);
      const refresh = last < refreshAfter;
      const delay = last && !refresh ? Math.max(0, last + EVERY - Date.now()) : 0;
      timer = setTimeout(() => {
        if (!document.hidden) void refetch({ cancelRefetch: refresh });
      }, delay);
    };
    schedule();
    document.addEventListener('visibilitychange', schedule);
    return () => { clearTimeout(timer); document.removeEventListener('visibilitychange', schedule); };
  }, [client, path, refetch, shown, refreshAfter, dataUpdatedAt, errorUpdatedAt]);
  return query;
}
