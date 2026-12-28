import { useQuery } from '@tanstack/react-query';
import { call } from './http';

type ModelsData = { models: string[]; more: string[] | null; labels?: Record<string, string> };

export function useModels() {
  const q = useQuery<ModelsData>({
    queryKey: ['models'], staleTime: query => query.state.data?.models?.length ? 5 * 60_000 : 0,
    queryFn: ({ signal }) => call('/api/models', { signal }),
  });
  return { first: q.data?.models ?? [], rest: q.data?.more ?? [], labels: q.data?.labels ?? {} };
}
