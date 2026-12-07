import { useQuery } from '@tanstack/react-query';
import { call } from '../../api/http';
import { extrasQuery } from '../../api/extras';
import type { SlimSession } from '../../api/types';

export type PrCheck = { name: string; state: string; bucket: string; url: string | null };
export type PrComment = { id: number; threadId: number; author: string; body: string; path: string | null; line: number | null; resolved: boolean };
export type PullRequest = {
  number: number; title: string; url: string; repo: string; state: string; branch: string; base: string;
  headSha: string | null; mergeable: string | null; mergeState: string | null; review: string | null;
  checks: PrCheck[]; checksTruncated: boolean; comments: PrComment[];
  files: { count: number; additions: number; deletions: number };
  autoMerge: boolean; autoMergeAllowed: boolean | null; queued: boolean; canWrite: boolean;
};
export type PrResult = PullRequest | { number: null };
export type PrAction = 'ready' | 'merge' | 'automerge' | 'reply' | 'resolve';

export const prPath = (id: string, url?: string) => '/s/' + encodeURIComponent(id) + '/pr' + (url ? '?' + new URLSearchParams({ pr: url }) : '');

export function useHasPr(session: SlimSession) {
  const extras = useQuery(extrasQuery(session.id));
  const bound = !!extras.data?.prs?.length;
  const branch = useQuery({
    queryKey: ['pr-branch', session.id], enabled: !bound && !!session.cwd && extras.isSuccess,
    staleTime: 30000, refetchOnWindowFocus: true, retry: false,
    queryFn: ({ signal }) => call<{ number: number | null }>('/api/ext/pr?' + new URLSearchParams({ id: session.id, peek: '1' }), { signal }),
  });
  return bound || typeof branch.data?.number === 'number';
}
