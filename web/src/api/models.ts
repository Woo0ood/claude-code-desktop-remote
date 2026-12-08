import { useQuery } from '@tanstack/react-query';
import { call } from './http';

export function useModels() {
  const q = useQuery<{ models: string[]; more: string[] | null }>({
    queryKey: ['models'], staleTime: query => query.state.data?.models?.length ? 5 * 60_000 : 0,
    queryFn: ({ signal }) => call('/api/models', { signal }),
  });
  return { first: q.data?.models ?? [], rest: q.data?.more ?? [] };
}
