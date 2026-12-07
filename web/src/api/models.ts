import { useQuery } from '@tanstack/react-query';
import { call } from './http';

export function useModels() {
  const q = useQuery({ queryKey: ['models'], staleTime: 5 * 60000, queryFn: ({ signal }) => call<{ models: string[]; more: string[] | null }>('/api/models', { signal }) });
  return { first: q.data?.models ?? [], rest: q.data?.more ?? [] };
}
